package main

// Turns the remote's 8-byte HID keyboard reports into macOS key events.
// Posting events needs the Accessibility permission.

import (
	"log"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var (
	cgEventCreateKeyboardEvent      func(source uintptr, key uint16, down bool) uintptr
	cgEventKeyboardSetUnicodeString func(event uintptr, length uintptr, str *uint16)
	cgEventPost                     func(tap uint32, event uintptr)
	cgEventSetFlags                 func(event uintptr, flags uint64)
	cgEventSetIntegerField          func(event uintptr, field uint32, value int64)
	axIsProcessTrusted              func() bool
)

func loadKeys() error {
	cg, err := dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	if err != nil {
		return err
	}
	as, err := dlopen("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices")
	if err != nil {
		return err
	}
	if _, err := dlopen("/System/Library/Frameworks/AppKit.framework/AppKit"); err != nil {
		return err
	}
	purego.RegisterLibFunc(&cgEventCreateKeyboardEvent, cg, "CGEventCreateKeyboardEvent")
	purego.RegisterLibFunc(&cgEventKeyboardSetUnicodeString, cg, "CGEventKeyboardSetUnicodeString")
	purego.RegisterLibFunc(&cgEventPost, cg, "CGEventPost")
	purego.RegisterLibFunc(&cgEventSetFlags, cg, "CGEventSetFlags")
	purego.RegisterLibFunc(&cgEventSetIntegerField, cg, "CGEventSetIntegerValueField")
	purego.RegisterLibFunc(&axIsProcessTrusted, as, "AXIsProcessTrusted")
	return nil
}

const (
	kCGHIDEventTap             = 0
	kCGKeyboardEventAutorepeat = 8
)

// modKeys are the left-side modifier key codes, in the order they go down.
var modKeys = [...]struct {
	flag uint64
	code uint16
}{{flagCommand, 55}, {flagShift, 56}, {flagOption, 58}, {flagControl, 59}}

type modStep struct {
	code  uint16
	flags uint64 // cumulative flags after this step
	down  bool
}

// holdTracker counts the modifiers held by remote "hold" actions, so other
// actions can carry them and two buttons holding the same modifier do not
// release it early. Safe for concurrent use.
type holdTracker struct {
	mu    sync.Mutex
	count map[uint64]int
}

func (h *holdTracker) mask() uint64 {
	var m uint64
	for f, n := range h.count {
		if n > 0 {
			m |= f
		}
	}
	return m
}

// merge adds the held modifiers to an action's own flags.
func (h *holdTracker) merge(flags uint64) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return flags | h.mask()
}

// apply records a hold press or release and returns the modifier events to post.
func (h *holdTracker) apply(hold uint64, down bool) []modStep {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.count == nil {
		h.count = map[uint64]int{}
	}
	var steps []modStep
	for _, m := range modKeys {
		if hold&m.flag == 0 {
			continue
		}
		was := h.count[m.flag]
		if down {
			h.count[m.flag]++
		} else if was > 0 {
			h.count[m.flag]--
		}
		if now := h.count[m.flag]; (was == 0) != (now == 0) {
			steps = append(steps, modStep{m.code, h.mask(), down})
		}
	}
	return steps
}

var holds holdTracker

type liveTyping struct {
	typed     []rune
	backspace func()
	insert    func(string)
}

func (t *liveTyping) update(text string) {
	next := []rune(text)
	common := 0
	for common < len(t.typed) && common < len(next) && t.typed[common] == next[common] {
		common++
	}
	for range t.typed[common:] {
		t.backspace()
	}
	if common < len(next) {
		t.insert(string(next[common:]))
	}
	t.typed = next
}

func postBackspace() {
	postKey(51)
}

var postReturn = func() {
	postKey(36)
}

func postKey(code uint16) {
	for _, down := range []bool{true, false} {
		ev := cgEventCreateKeyboardEvent(0, code, down)
		cgEventSetFlags(ev, 0)
		cgEventPost(kCGHIDEventTap, ev)
		cfRelease(ev)
	}
}

var postTextChunk = func(chunk []uint16) {
	for _, down := range []bool{true, false} {
		ev := cgEventCreateKeyboardEvent(0, 0, down)
		cgEventKeyboardSetUnicodeString(ev, uintptr(len(chunk)), &chunk[0])
		cgEventSetFlags(ev, 0)
		cgEventPost(kCGHIDEventTap, ev)
		cfRelease(ev)
	}
}

func typeText(s string) {
	units := utf16.Encode([]rune(s))
	for len(units) > 0 {
		n := min(20, len(units))
		// Leave a high surrogate with its low surrogate in the next event.
		if units[n-1] >= 0xD800 && units[n-1] <= 0xDBFF {
			n--
		}
		postTextChunk(units[:n])
		units = units[n:]
	}
}

// postAction sends a mapped action's press or release; isRepeat marks an auto-repeated key-down.
func postAction(a macAction, down, isRepeat bool) {
	switch {
	case a.hold != 0:
		for _, st := range holds.apply(a.hold, down) {
			e := cgEventCreateKeyboardEvent(0, st.code, st.down)
			// CGEventCreateKeyboardEvent already makes these kCGEventFlagsChanged (12); the flags carry the state.
			cgEventSetFlags(e, st.flags)
			cgEventPost(kCGHIDEventTap, e)
			cfRelease(e)
		}
	case a.key >= 0:
		e := cgEventCreateKeyboardEvent(0, uint16(a.key), down)
		// Modifiers held by the remote go with the key, e.g. remote ⌘ + remote J.
		if flags := holds.merge(a.flags); flags != 0 {
			cgEventSetFlags(e, flags)
		}
		if isRepeat {
			cgEventSetIntegerField(e, kCGKeyboardEventAutorepeat, 1)
		}
		cgEventPost(kCGHIDEventTap, e)
		cfRelease(e)
	case a.nx >= 0:
		postMediaKey(a.nx, down)
	}
}

type nsPoint struct{ x, y float64 }

var (
	selOtherEvent = objc.RegisterName(
		"otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:")
	selCGEvent          = objc.RegisterName("CGEvent")
	selStandardDefaults = objc.RegisterName("standardUserDefaults")
	selIntegerForKey    = objc.RegisterName("integerForKey:")
	selObjectForKey     = objc.RegisterName("objectForKey:")
	selStringWithUTF8   = objc.RegisterName("stringWithUTF8String:")
)

// systemRepeatDelay and systemRepeatInterval follow the Keyboard settings
// ("Delay until repeat" and "Key repeat rate"), read on every press.
// The global defaults InitialKeyRepeat and KeyRepeat count 15 ms ticks.
func systemRepeatDelay() time.Duration {
	return repeatDefault("InitialKeyRepeat", 500*time.Millisecond)
}

func systemRepeatInterval() time.Duration { return repeatDefault("KeyRepeat", 50*time.Millisecond) }

func repeatDefault(key string, fallback time.Duration) time.Duration {
	ud := objc.ID(objc.GetClass("NSUserDefaults")).Send(selStandardDefaults)
	k := objc.ID(objc.GetClass("NSString")).Send(selStringWithUTF8, key+"\x00")
	if ud == 0 || k == 0 || ud.Send(selObjectForKey, k) == 0 {
		return fallback
	}
	d := time.Duration(objc.Send[int](ud, selIntegerForKey, k)) * 15 * time.Millisecond
	if d < 15*time.Millisecond || d > 5*time.Second {
		return fallback
	}
	return d
}

// mediaKeyEvent makes the system-defined NSEvent the keyboard's media keys send, 0 on failure.
func mediaKeyEvent(nx int, down bool) objc.ID {
	state := 0xb
	if down {
		state = 0xa
	}
	// Looked up here, not at init: AppKit is only loaded by loadKeys.
	return objc.ID(objc.GetClass("NSEvent")).Send(selOtherEvent,
		uint(14),             // NSEventTypeSystemDefined
		nsPoint{},            // location
		uint(state<<8),       // modifierFlags
		float64(0),           // timestamp
		int(0),               // windowNumber
		objc.ID(0),           // context
		int16(8),             // subtype: NX_SUBTYPE_AUX_CONTROL_BUTTONS
		int(nx<<16|state<<8), // data1
		int(-1))              // data2
}

// postMediaKey sends a media key (volume, play …) the way the keyboard does.
func postMediaKey(nx int, down bool) {
	ev := mediaKeyEvent(nx, down)
	if ev == 0 {
		log.Println("创建媒体键事件失败")
		return
	}
	cgEventPost(kCGHIDEventTap, uintptr(ev.Send(selCGEvent)))
}

// keyState tracks which keys a report holds, so a dropped connection can release them.
type keyState struct{ held [6]byte }

func contains(list []byte, k byte) bool {
	for _, v := range list {
		if v == k {
			return true
		}
	}
	return false
}

// report applies one HID report (modifier, reserved, 6 key slots) and calls onKey per change.
func (s *keyState) report(r []byte, onKey func(u byte, down bool)) {
	now := r[2:8]
	for _, k := range s.held {
		if k != 0 && !contains(now, k) {
			onKey(k, false)
		}
	}
	for _, k := range now {
		if k != 0 && !contains(s.held[:], k) {
			onKey(k, true)
		}
	}
	copy(s.held[:], now)
}

func (s *keyState) releaseAll(onKey func(u byte, down bool)) {
	for _, k := range s.held {
		if k != 0 {
			onKey(k, false)
		}
	}
	s.held = [6]byte{}
}
