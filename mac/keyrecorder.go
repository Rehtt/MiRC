package main

// A field that records one key with any modifiers: plain letters, digits
// and punctuation too, which MyGo's ShortcutRecorder leaves for typing.

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// keyAccelNames maps MyGo keys to the names parseAccelerator knows.
var keyAccelNames = func() map[ui.Key]string {
	m := map[ui.Key]string{
		ui.KeyEnter: "Enter", ui.KeyTab: "Tab", ui.KeySpace: "Space", ui.KeyBackspace: "Backspace",
		ui.KeyEscape: "Escape", ui.KeyDelete: "Delete", ui.KeyHome: "Home", ui.KeyEnd: "End",
		ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
		ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
		ui.KeyMinus: "-", ui.KeyEqual: "=", ui.KeyComma: ",", ui.KeyPeriod: ".", ui.KeySlash: "/",
		ui.KeySemicolon: ";", ui.KeyQuote: "'", ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]",
		ui.KeyBackslash: "\\", ui.KeyBackquote: "`",
	}
	for k := ui.KeyA; k <= ui.KeyZ; k++ {
		m[k] = string(rune('A' + k - ui.KeyA))
	}
	for k := ui.Key0; k <= ui.Key9; k++ {
		m[k] = string(rune('0' + k - ui.Key0))
	}
	for k := ui.KeyF1; k <= ui.KeyF12; k++ {
		m[k] = "F" + string(rune('1'+k-ui.KeyF1))
	}
	m[ui.KeyF10], m[ui.KeyF11], m[ui.KeyF12] = "F10", "F11", "F12"
	return m
}()

var keySymbols = map[string]string{
	"Enter": "Return", "Space": "空格", "Backspace": "Delete 退格", "Delete": "⌦",
	"Left": "←", "Right": "→", "Up": "↑", "Down": "↓",
}

// keyText shows an accelerator from the key recorder as macOS menus do: "⌃⌥⇧⌘J", "空格".
func keyText(acc string) string {
	parts := strings.Split(acc, "+")
	if _, ok := modifierFlag(parts[len(parts)-1]); ok {
		return keyText(acc+"+") + " 按住" // modifiers only: held while the button is down
	}
	var mods string
	has := map[string]bool{}
	for _, p := range parts[:len(parts)-1] {
		has[p] = true
	}
	for _, m := range [...]struct{ name, sym string }{{"Ctrl", "⌃"}, {"Alt", "⌥"}, {"Shift", "⇧"}, {"Super", "⌘"}} {
		if has[m.name] {
			mods += m.sym
		}
	}
	name := strings.ToUpper(parts[len(parts)-1])
	if len(name) > 1 {
		name = parts[len(parts)-1]
	}
	if t, ok := keySymbols[name]; ok {
		name = t
	}
	return mods + name
}

// accelOf writes a key event as an accelerator, "" for a key it cannot name.
func accelOf(k ui.KeyEvent) string {
	name, ok := keyAccelNames[k.Key]
	if !ok {
		return ""
	}
	return modsAccel(k.Mods) + name
}

// modsAccel writes modifiers as accelerator prefix, "Super+Shift+".
func modsAccel(mods ui.Modifiers) string {
	var b strings.Builder
	for _, m := range [...]struct {
		mod  ui.Modifiers
		name string
	}{{ui.Super, "Super"}, {ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}} {
		if mods&m.mod != 0 {
			b.WriteString(m.name + "+")
		}
	}
	return b.String()
}

// isModifierCode reports whether a key code is a modifier key.
func isModifierCode(c ui.KeyCode) bool {
	switch c {
	case ui.CodeSuperLeft, ui.CodeSuperRight, ui.CodeAltLeft, ui.CodeAltRight,
		ui.CodeControlLeft, ui.CodeControlRight, ui.CodeShiftLeft, ui.CodeShiftRight:
		return true
	}
	return false
}

var (
	keyFieldStyle = s.Of(s.MinWidth(140), s.Padding(6, 10), s.Radius(6), s.Justify(s.Center), s.Align(s.Center),
		s.Background(s.Palette.Surface), s.Cursor(s.CursorDefault))
	keyFieldRecording = s.Background(s.Palette.Accent.Alpha(0.15))
)

// keyRecorder edits value, an accelerator such as "J" or "Super+Shift+K".
// A click starts recording; the next key, with any modifiers, is taken.
// Escape or Tab alone stop recording (both are presets). onRecording, if
// set, runs as recording starts and stops.
func keyRecorder(value *ui.Signal[string], label string, onRecording func(bool)) ui.Element {
	recording := ui.NewSignal(false)
	hint := ui.NewSignal("")
	var pending ui.Modifiers // modifiers pressed since recording started, with no key between
	if onRecording != nil {
		ui.Effect(func() { onRecording(recording.Get()) })
	}
	shown := func() string {
		switch {
		case recording.Get() && hint.Get() != "":
			return hint.Get()
		case recording.Get():
			return "请按一个键"
		case value.Get() == "":
			return "点击录制按键"
		}
		return keyText(value.Get())
	}
	return ui.Box().Style(keyFieldStyle, s.Dynamic(func() s.Attr {
		if recording.Get() {
			return keyFieldRecording
		}
		return s.Of()
	})).Focusable().Role(ui.RoleButton).Label(label).
		OnClick(func() { hint.Set(""); pending = 0; recording.Set(true) }).
		OnFocus(func(in bool) {
			if !in {
				recording.Set(false)
			}
		}).
		OnKey(func(k ui.KeyEvent) bool {
			if !recording.Peek() || k.Repeat {
				return false
			}
			switch {
			case k.Key == ui.KeyUnknown:
				if isModifierCode(k.Code) {
					pending |= k.Mods
					hint.Set(keyText(strings.TrimSuffix(modsAccel(pending), "+")))
				}
				return true
			case k.Key == ui.KeyTab && k.Mods == 0:
				return false
			case k.Key == ui.KeyEscape && k.Mods == 0:
				recording.Set(false)
				return true
			}
			pending = 0
			acc := accelOf(k)
			if acc == "" {
				hint.Set("不支持这个键")
				return true
			}
			value.Set(acc)
			recording.Set(false)
			return true
		}).
		OnKeyUp(func(k ui.KeyEvent) bool {
			// All modifiers let go with no key between: record them as a hold.
			if !recording.Peek() || !isModifierCode(k.Code) || k.Mods != 0 || pending == 0 {
				return false
			}
			value.Set(strings.TrimSuffix(modsAccel(pending), "+"))
			pending = 0
			hint.Set("")
			recording.Set(false)
			return true
		}).
		Children(func() { ui.Text(shown) })
}
