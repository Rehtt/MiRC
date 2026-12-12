package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDictationSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var applied keymap
	var appliedKey string
	st := newSettings(func(m keymap, key string) { applied, appliedKey = m, key })
	st.fill(defaultKeymap())
	tt := ui.NewTester(st.view, 560, 540)
	const macLabel = "语音输入（系统识别，实时）"
	for _, r := range st.rows {
		for _, label := range []string{"语音输入（DeepSeek）", macLabel} {
			if slices.Contains(r.labels, label) != (r.button.name == "语音") {
				t.Errorf("unexpected availability of %s for %s", label, r.button.name)
			}
		}
	}
	tt.Scroll(ui.Point{X: 250, Y: 250}, 0, 1000)
	if err := tt.Click("语音 的动作"); err != nil {
		t.Fatal(err)
	}
	tt.KeyPress(0, ui.KeyHome)
	tt.KeyPress(0, ui.KeyDown)
	tt.KeyPress(0, ui.KeyEnter)
	save := func() {
		t.Helper()
		if err := tt.Click("保存"); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if applied != nil || !tt.HasText("语音：请填写 DeepSeek 密钥") {
		t.Fatal("missing key was not rejected")
	}
	if _, err := os.Stat(keymapPath()); !os.IsNotExist(err) {
		t.Fatal("mapping written before validation", err)
	}
	if err := tt.Click("DeepSeek 密钥"); err != nil {
		t.Fatal(err)
	}
	tt.Type("test-key")
	if !tt.TextInputState().Traits.Secure {
		t.Fatal("key field is not masked")
	}
	save()
	if applied["语音"].Action != actionDictate || appliedKey != "test-key" {
		t.Fatal("key and mapping were not applied together")
	}
	if m, err := loadKeymap(); err != nil || m["语音"] != applied["语音"] {
		t.Fatal("dictate mapping was not saved", err)
	}
	if key, err := loadDeepSeekKey(); err != nil || key != appliedKey {
		t.Fatal("key was not saved", err)
	}
	for path, want := range map[string]os.FileMode{deepSeekKeyPath(): 0o600, filepath.Dir(deepSeekKeyPath()): 0o700} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("expected %s mode %o, stat: %v %v", path, want, info, err)
		}
	}
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatal(err)
	}
	st.key.Set("")
	save()
	if applied["语音"].Action != actionNone || appliedKey != "" {
		t.Fatal("cleared settings were not applied")
	}
	if _, err := os.Stat(deepSeekKeyPath()); !os.IsNotExist(err) {
		t.Fatal("empty key should remove the file", err)
	}
	st.rows[11].action.Set(macLabel)
	save()
	if applied["语音"].Action != actionDictateMac || appliedKey != "" {
		t.Fatal("system speech should save without a DeepSeek key")
	}
	if m, err := loadKeymap(); err != nil || m["语音"] != applied["语音"] {
		t.Fatal("system speech mapping was not saved", err)
	}
}

func TestSettingsView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var applied keymap
	st := newSettings(func(m keymap, _ string) { applied = m })
	st.fill(defaultKeymap())
	tt := ui.NewTester(st.view, 560, 660)
	if !tt.HasText("按键映射") || !tt.HasText("确定") {
		t.Fatalf("texts %q", tt.Texts())
	}

	// Custom without a recorded shortcut is refused.
	menu := st.rows[7]
	if menu.button.name != "菜单" {
		t.Fatalf("row 7 is %s", menu.button.name)
	}
	menu.action.Set(labelOf(actionKey))
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	if applied != nil || !tt.HasText("菜单：请录制按键") {
		t.Fatalf("saved an incomplete custom row; texts %q", tt.Texts())
	}

	menu.single.Set("Super+Shift+K")
	st.rows[10].action.Set("播放 / 暂停") // 电源
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	if applied["菜单"].Shortcut != "Super+Shift+K" || applied["电源"].Action != "play" {
		t.Fatalf("applied %+v", applied)
	}
	if saved, _ := loadKeymap(); saved["菜单"] != applied["菜单"] {
		t.Fatalf("file has %+v", saved["菜单"])
	}

	if err := tt.Click("恢复默认"); err != nil {
		t.Fatal(err)
	}
	if st.rows[7].action.Peek() != "不发送" {
		t.Fatalf("defaults not restored: %s", st.rows[7].action.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside bindings at %v", u)
	}
}

// Drives the real widgets: open the select, choose with the keyboard, record a chord.
func TestSettingsInteraction(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var applied keymap
	st := newSettings(func(m keymap, _ string) { applied = m })
	st.fill(defaultKeymap())
	tt := ui.NewTester(st.view, 560, 660)

	if err := tt.Click("菜单 的动作"); err != nil {
		t.Fatal(err)
	}
	tt.KeyPress(0, ui.KeyEnd) // last option: 自定义按键…
	tt.KeyPress(0, ui.KeyEnter)
	if got := st.rows[7].action.Peek(); got != labelOf(actionKey) {
		t.Fatalf("select chose %q", got)
	}
	if err := tt.Click("菜单 的按键"); err != nil {
		t.Fatalf("recorder not shown: %v; texts %q", err, tt.Texts())
	}
	tt.KeyPress(ui.Super|ui.Alt, ui.KeyJ)
	if got := st.rows[7].single.Peek(); got != "Super+Alt+J" || !tt.HasText("⌥⌘J") {
		t.Fatalf("recorded %q; texts %q", got, tt.Texts())
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	a := resolve(applied["菜单"])
	if a.key != 38 || a.flags != flagCommand|flagOption || a.repeats() {
		t.Fatalf("菜单 resolves to %+v from %+v", a, applied["菜单"])
	}
}

// The key recorder takes plain keys, Shift, and ⌘⌥⌃ chords alike.
func TestSettingsSingleKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var applied keymap
	st := newSettings(func(m keymap, _ string) { applied = m })
	st.fill(defaultKeymap())
	tt := ui.NewTester(st.view, 560, 660)

	record := func(row int, mods ui.Modifiers, key ui.Key) {
		t.Helper()
		st.rows[row].action.Set(labelOf(actionKey))
		tt.Frame()
		if err := tt.Click(st.rows[row].button.name + " 的按键"); err != nil {
			t.Fatalf("key recorder not shown: %v; texts %q", err, tt.Texts())
		}
		tt.KeyPress(mods, key)
	}
	record(7, 0, ui.KeyJ)                  // 菜单 -> J
	record(10, ui.Shift, ui.KeySlash)      // 电源 -> ⇧/
	record(11, ui.Ctrl, ui.KeyBracketLeft) // 语音 -> ⌃[
	record(6, ui.Super|ui.Shift, ui.KeyQ)  // 主页 -> ⇧⌘Q
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		key    int
		flags  uint64
		repeat bool
		text   string
	}{
		{"菜单", 38, 0, true, "J"},
		{"电源", 44, flagShift, true, "⇧/"},
		{"语音", 33, flagControl, false, "⌃["},
		{"主页", 12, flagCommand | flagShift, false, "⇧⌘Q"},
	} {
		a := resolve(applied[c.name])
		if a.key != c.key || a.flags != c.flags || a.repeats() != c.repeat {
			t.Errorf("%s -> %+v from %+v", c.name, a, applied[c.name])
		}
		if got := keyText(applied[c.name].Shortcut); got != c.text {
			t.Errorf("%s shows %q, want %q", c.name, got, c.text)
		}
	}

	// A file from the old recorder ("custom") loads as 自定义按键.
	old, _ := loadKeymap()
	old["上"] = binding{Action: actionCustom, Shortcut: "Super+Shift+k"}
	if err := saveKeymap(old); err != nil {
		t.Fatal(err)
	}
	saved, _ := loadKeymap()
	st2 := newSettings(func(keymap, string) {})
	st2.fill(saved)
	if st2.rows[0].action.Peek() != labelOf(actionKey) || st2.rows[0].single.Peek() != "Super+Shift+k" ||
		keyText("Super+Shift+k") != "⇧⌘K" {
		t.Fatalf("old custom row reads as %q %q", st2.rows[0].action.Peek(), st2.rows[0].single.Peek())
	}
	if a := resolve(saved["上"]); a.key != 40 || a.flags != flagCommand|flagShift {
		t.Fatalf("old custom resolves to %+v", a)
	}
}

// A modifier pressed and let go on its own records as a hold; a key after it records a chord.
func TestSettingsRecordModifiers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newSettings(func(keymap, string) {})
	st.fill(defaultKeymap())
	tt := ui.NewTester(st.view, 560, 660)
	start := func() {
		t.Helper()
		st.rows[7].action.Set(labelOf(actionKey))
		tt.Frame()
		if err := tt.Click("菜单 的按键"); err != nil {
			t.Fatal(err)
		}
	}
	start()
	tt.CodeDown(ui.Super, ui.CodeSuperLeft)
	tt.CodeUp(0, ui.CodeSuperLeft)
	if got := st.rows[7].single.Peek(); got != "Super" {
		t.Fatalf("recorded %q", got)
	}
	start()
	tt.CodeDown(ui.Super, ui.CodeSuperLeft)
	tt.CodeDown(ui.Super|ui.Shift, ui.CodeShiftLeft)
	tt.CodeUp(ui.Super, ui.CodeShiftLeft)
	if got := st.rows[7].single.Peek(); got != "Super" {
		t.Fatalf("recorded early: %q", got)
	}
	start()
	tt.CodeDown(ui.Super, ui.CodeSuperLeft)
	tt.CodeDown(ui.Super|ui.Shift, ui.CodeShiftLeft)
	tt.CodeUp(ui.Super, ui.CodeShiftLeft)
	tt.CodeUp(0, ui.CodeSuperLeft)
	if got := st.rows[7].single.Peek(); got != "Super+Shift" {
		t.Fatalf("recorded %q", got)
	}
	start()
	tt.CodeDown(ui.Super, ui.CodeSuperLeft)
	tt.KeyPress(ui.Super, ui.KeyJ)
	tt.CodeUp(0, ui.CodeSuperLeft)
	if got := st.rows[7].single.Peek(); got != "Super+J" {
		t.Fatalf("recorded %q", got)
	}
}
