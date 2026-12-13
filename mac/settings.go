package main

// The key mapping window, drawn with MyGo's native UI.

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type settingsRow struct {
	button remoteButton
	labels []string
	action *ui.Signal[string] // preset label shown in the select
	single *ui.Signal[string] // accelerator, for "key"
}

type settings struct {
	win     *mygo.Window
	rows    []*settingsRow
	status  *ui.Signal[string]
	key     *ui.Signal[string]
	apply   func(keymap, string)
	writing bool

	live    bool       // a real window, not a test: recording may touch the app menu
	menu    *mygo.Menu // the app menu, while recording took it away
	menuOff bool
}

func labelOf(id string) string {
	p, _ := presetByID(id)
	return p.label
}

func newSettings(apply func(keymap, string)) *settings {
	st := &settings{status: ui.NewSignal(""), key: ui.NewSignal(""), apply: apply}
	for _, b := range remoteButtons {
		var labels []string
		for _, p := range presets {
			if dictationFor(p.id) == dictationNone || b.name == "语音" {
				labels = append(labels, p.label)
			}
		}
		st.rows = append(st.rows, &settingsRow{
			button: b,
			labels: labels,
			action: ui.NewSignal(presets[0].label),
			single: ui.NewSignal(""),
		})
	}
	return st
}

// fill shows m in the rows.
func (st *settings) fill(m keymap) {
	for _, r := range st.rows {
		b := m[r.button.name]
		p, ok := presetByID(b.Action)
		if !ok {
			p = presets[0]
		}
		r.action.Set(p.label)
		single := ""
		if b.Action == actionKey {
			single = b.Shortcut
		}
		r.single.Set(single)
	}
}

// collect reads the rows back into a keymap, or names the first incomplete row.
func (st *settings) collect() (keymap, string) {
	m := keymap{}
	for _, r := range st.rows {
		p, _ := presetByLabel(r.action.Peek())
		b := binding{Action: p.id}
		if p.id == actionKey {
			b.Shortcut = r.single.Peek()
			if b.Shortcut == "" {
				return nil, r.button.name + "：请录制按键"
			}
			if _, err := parseAccelerator(b.Shortcut); err != nil {
				return nil, r.button.name + "：" + err.Error()
			}
		}
		m[r.button.name] = b
	}
	return m, ""
}

var (
	pageStyle  = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Gap(12), s.Padding(20))
	titleStyle = s.Of(s.FontSize(18), s.FontWeight(s.Bold))
	hintStyle  = s.TextColor(s.Palette.TextMuted)
	gridStyle  = s.Of(s.Columns(s.Tracks(s.Fixed(64), s.Fixed(216), s.Fr(1))), s.GapX(12), s.GapY(8),
		s.Align(s.Center))
	barStyle = s.Of(s.Gap(8), s.Align(s.Center))
)

func (st *settings) view() {
	ui.Column().Style(pageStyle).Children(func() {
		ui.Text("按键映射").Style(titleStyle)
		ui.Text("「自定义按键」可录制单键、组合键或单独按住 ⌘ ⌥ ⌃ ⇧。Esc、Tab 请用预设。\n「保存」更新 Mac 映射。「写入 ESP32」更新板上键位，停止接管后生效。语音输入和密钥仅在 Mac 使用，板上对应键不发送按键。").Style(hintStyle)
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Box().Style(gridStyle).Children(func() {
				for _, r := range st.rows {
					r := r
					ui.Text(r.button.name)
					ui.Select(r.action, r.labels).Label(r.button.name + " 的动作")
					ui.Show(func() bool { return r.action.Get() == labelOf(actionKey) }, func() {
						keyRecorder(r.single, r.button.name+" 的按键", st.recording)
					}, func() {
						ui.Text("")
					})
				}
			})
		})
		ui.Row().Style(barStyle).Children(func() {
			ui.Text("DeepSeek 密钥")
			ui.TextInput(st.key).Password(true).Placeholder("sk-…（仅 DeepSeek 语音输入需要）").
				Label("DeepSeek 密钥").Style(s.Grow(1))
		})
		ui.Row().Style(barStyle).Children(func() {
			ui.Button("恢复默认").OnClick(func() {
				st.fill(defaultKeymap())
				st.status.Set("已载入默认键位，请保存或写入")
			})
			ui.Text(st.status).Style(hintStyle, s.Grow(1))
			ui.Button("写入 ESP32").OnClick(st.writeBoard)
			ui.PrimaryButton("保存").OnClick(st.save)
		})
	})
}

// recording takes the app menu away while a key is recorded: its key
// equivalents (⌘Q, ⌘W …) would otherwise run before the field sees them.
func (st *settings) recording(on bool) {
	if !st.live {
		return
	}
	switch {
	case on && !st.menuOff:
		st.menu, st.menuOff = mygo.App.Menu(), true
		mygo.App.SetMenu(nil)
	case !on && st.menuOff:
		mygo.App.SetMenu(st.menu)
		st.menu, st.menuOff = nil, false
	}
}

func (st *settings) writeBoard() {
	if st.writing {
		return
	}
	m, problem := st.collect()
	if problem != "" {
		st.status.Set(problem)
		return
	}
	st.writing = true
	st.status.Set("正在写入 ESP32…")
	go func() {
		err := board.write(m, sendHIDMap)
		mygo.RunOnMain(func() {
			st.writing = false
			if err != nil {
				st.status.Set(err.Error())
				return
			}
			st.status.Set("已写入 ESP32，停止接管后生效")
			logInfo("已写入 ESP32 HID 映射")
		})
	}()
}

func (st *settings) save() {
	m, problem := st.collect()
	if problem != "" {
		st.status.Set(problem)
		return
	}
	key := strings.TrimSpace(st.key.Peek())
	if m["语音"].Action == actionDictate && key == "" {
		st.status.Set("语音：请填写 DeepSeek 密钥")
		return
	}
	previousKey, err := loadDeepSeekKey()
	if err != nil {
		st.status.Set("读取密钥失败：" + err.Error())
		return
	}
	if err := saveDeepSeekKey(key); err != nil {
		st.status.Set("保存密钥失败：" + err.Error())
		return
	}
	if err := saveKeymap(m); err != nil {
		if key != previousKey {
			if rollbackErr := saveDeepSeekKey(previousKey); rollbackErr != nil {
				st.status.Set("保存映射失败，恢复原密钥失败：" + rollbackErr.Error())
				return
			}
		}
		st.status.Set("保存失败：" + err.Error())
		return
	}
	st.apply(m, key)
	st.status.Set("已保存到 Mac 并生效")
	logInfo("按键映射已保存")
}

// open shows the window, making it on first use; current is the mapping in effect.
func (st *settings) open(current keymap, key string) {
	if st.win != nil {
		st.win.Show()
		st.win.Focus()
		return
	}
	st.fill(current)
	st.key.Set(key)
	st.status.Set("")
	st.live = true
	st.win = mygo.NewWindow(mygo.WindowOptions{
		Title:     "MiRC 按键映射",
		Width:     560,
		Height:    660,
		MinWidth:  480,
		MinHeight: 360,
		StateKey:  "keymap",
		Content:   ui.View(st.view),
	})
	st.win.OnClosed(func() { st.win = nil })
	mygo.App.Focus()
}
