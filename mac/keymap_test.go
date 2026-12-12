package main

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestParseAccelerator(t *testing.T) {
	cases := []struct {
		in    string
		key   int
		flags uint64
	}{
		{"Super+Shift+K", 40, flagCommand | flagShift},
		{"Ctrl+Alt+Space", 49, flagControl | flagOption},
		{"F5", 96, 0},
		{"Super+Left", 123, flagCommand},
	}
	for _, c := range cases {
		a, err := parseAccelerator(c.in)
		if err != nil || a.key != c.key || a.flags != c.flags {
			t.Errorf("%s: got %+v %v, want key %d flags %x", c.in, a, err, c.key, c.flags)
		}
	}
	if _, err := parseAccelerator("Hyper+K"); err == nil {
		t.Error("unknown modifier accepted")
	}
}

// Every accelerator the recorder can produce must map. MyGo writes none for [ ] and `,
// so the recorder cannot record those keys.
func TestRecorderAcceleratorsMap(t *testing.T) {
	keys := []ui.Key{ui.KeyA, ui.KeyZ, ui.Key0, ui.Key9, ui.KeySpace, ui.KeyEnter, ui.KeyEscape,
		ui.KeyLeft, ui.KeyUp, ui.KeyF1, ui.KeyF12, ui.KeyComma, ui.KeySlash, ui.KeyMinus, ui.KeyEqual,
		ui.KeyHome, ui.KeyPageDown, ui.KeyDelete, ui.KeyBackspace, ui.KeyTab}
	for _, k := range keys {
		acc := ui.KeyShortcut{Mods: ui.Super | ui.Shift, Key: k}.Accelerator()
		if _, err := parseAccelerator(acc); err != nil {
			t.Errorf("%s: %v", acc, err)
		}
	}
}

func TestReleaseMatchesPress(t *testing.T) {
	m := defaultKeymap()
	mp := newMapper(m)
	down := mp.event(0x52, true) // 上 -> up arrow
	m["上"] = binding{Action: "space"}
	mp.set(m) // remapped while held
	up := mp.event(0x52, false)
	if down.key != 126 || up.key != 126 {
		t.Fatalf("release sent %d, press sent %d; want both 126", up.key, down.key)
	}
	if a := mp.event(0x52, true); a.key != 49 {
		t.Fatalf("next press sent %d, want 49 (space)", a.key)
	}
}

func TestDefaultsDisableMenuAndPower(t *testing.T) {
	mp := newMapper(defaultKeymap())
	for _, u := range []byte{0x65, 0x66, 0x3E} {
		if a := mp.event(u, true); !a.none() {
			t.Errorf("%s sends %+v by default", keyName(u), a)
		}
	}
}

func TestSaveLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := defaultKeymap()
	m["菜单"] = binding{Action: actionCustom, Shortcut: "Super+Shift+K"}
	m["电源"] = binding{Action: "play"}
	if err := saveKeymap(m); err != nil {
		t.Fatal(err)
	}
	got, err := loadKeymap()
	if err != nil {
		t.Fatal(err)
	}
	if got["菜单"] != (binding{Action: actionKey, Shortcut: "Super+Shift+K"}) || got["电源"] != m["电源"] || got["上"].Action != "up" {
		t.Fatalf("loaded %+v", got)
	}
	// A corrupt file falls back to the defaults with an error.
	os.WriteFile(keymapPath(), []byte("{"), 0o600)
	if d, err := loadKeymap(); err == nil || d["上"].Action != "up" {
		t.Fatalf("corrupt file: %v %+v", err, d)
	}
}

func TestParseHold(t *testing.T) {
	for _, c := range []struct {
		in   string
		hold uint64
	}{{"Super", flagCommand}, {"Super+Shift", flagCommand | flagShift}, {"Ctrl+Alt", flagControl | flagOption}} {
		a, err := parseAccelerator(c.in)
		if err != nil || a.hold != c.hold || a.key != -1 || a.nx != -1 || a.none() || a.repeats() {
			t.Errorf("%s: %+v %v", c.in, a, err)
		}
	}
	if keyText("Super") != "⌘ 按住" || keyText("Super+Shift") != "⇧⌘ 按住" {
		t.Errorf("text %q %q", keyText("Super"), keyText("Super+Shift"))
	}
}

func TestHoldTracker(t *testing.T) {
	var h holdTracker
	if got := h.merge(flagShift); got != flagShift {
		t.Fatalf("merge %x", got)
	}
	steps := h.apply(flagCommand|flagShift, true)
	if len(steps) != 2 || steps[0].code != 55 || steps[0].flags != flagCommand ||
		steps[1].code != 56 || steps[1].flags != flagCommand|flagShift || !steps[1].down {
		t.Fatalf("down steps %+v", steps)
	}
	if got := h.merge(0); got != flagCommand|flagShift {
		t.Fatalf("merge %x", got)
	}
	// A second button holding ⌘ posts nothing, and its release keeps ⌘ held.
	if s := h.apply(flagCommand, true); len(s) != 0 {
		t.Fatalf("second hold %+v", s)
	}
	if s := h.apply(flagCommand, false); len(s) != 0 {
		t.Fatalf("partial release %+v", s)
	}
	steps = h.apply(flagCommand|flagShift, false)
	if len(steps) != 2 || steps[0].down || steps[0].flags != flagShift || steps[1].flags != 0 {
		t.Fatalf("up steps %+v", steps)
	}
	if got := h.merge(flagOption); got != flagOption {
		t.Fatalf("merge after release %x", got)
	}
}

func TestDictateBinding(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := defaultKeymap()
	if m["语音"].Action != actionNone {
		t.Fatal("unexpected default voice action")
	}
	for id, mode := range map[string]dictationMode{"dictate": dictationDeepSeek, "dictate_mac": dictationMac} {
		m["语音"] = binding{Action: id}
		m["上"] = binding{Action: id}
		if err := saveKeymap(m); err != nil {
			t.Fatal(err)
		}
		got, err := loadKeymap()
		if err != nil || got["语音"] != m["语音"] || got["上"].Action != "up" {
			t.Fatalf("loaded keymap = %+v, err = %v", got, err)
		}
		mp := newMapper(got)
		if mp.dictating() != mode || !resolve(got["语音"]).none() || !mp.event(0x3e, true).none() || !mp.event(0x3e, false).none() {
			t.Errorf("%s should select its engine and suppress the voice key event", id)
		}
	}
}
