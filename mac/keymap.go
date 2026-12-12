package main

// User-editable mapping from remote buttons to Mac actions, saved in
// ~/.config/mirc/keymap.json. An action is a named preset (arrow keys,
// media keys …), "none", or a custom shortcut as an accelerator string
// ("Super+Shift+K").

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// remoteButton is one physical button, by its HID usage.
type remoteButton struct {
	usage byte
	name  string
}

// The buttons in the order the settings window lists them.
var remoteButtons = []remoteButton{
	{0x52, "上"}, {0x51, "下"}, {0x50, "左"}, {0x4F, "右"},
	{0x28, "确定"}, {0xF1, "返回"}, {0x4A, "主页"}, {0x65, "菜单"},
	{0x80, "音量+"}, {0x81, "音量-"}, {0x66, "电源"}, {0x3E, "语音"},
}

func keyName(u byte) string {
	for _, b := range remoteButtons {
		if b.usage == u {
			return b.name
		}
	}
	return fmt.Sprintf("0x%02X", u)
}

// preset is a Mac action that needs no recording.
type preset struct {
	id, label string
	mac       int // virtual key code, or -1
	nx        int // NX_KEYTYPE_* media key, or -1
}

const (
	actionNone       = "none"
	actionDictate    = "dictate"
	actionDictateMac = "dictate_mac"
	actionCustom     = "custom" // older files: a shortcut from MyGo's recorder, read as actionKey
	actionKey        = "key"    // one recorded key with any modifiers
)

type dictationMode int

const (
	dictationNone dictationMode = iota
	dictationDeepSeek
	dictationMac
)

func dictationFor(action string) dictationMode {
	switch action {
	case actionDictate:
		return dictationDeepSeek
	case actionDictateMac:
		return dictationMac
	default:
		return dictationNone
	}
}

var presets = []preset{
	{actionNone, "不发送", -1, -1},
	{actionDictate, "语音输入（DeepSeek）", -1, -1},
	{actionDictateMac, "语音输入（系统识别，实时）", -1, -1},
	{"up", "↑ 上方向键", 126, -1},
	{"down", "↓ 下方向键", 125, -1},
	{"left", "← 左方向键", 123, -1},
	{"right", "→ 右方向键", 124, -1},
	{"return", "Return 回车", 36, -1},
	{"escape", "Esc", 53, -1},
	{"space", "空格", 49, -1},
	{"tab", "Tab", 48, -1},
	{"delete", "Delete 退格", 51, -1},
	{"home", "Home", 115, -1},
	{"end", "End", 119, -1},
	{"pageup", "Page Up", 116, -1},
	{"pagedown", "Page Down", 121, -1},
	{"f5", "F5", 96, -1},
	{"volup", "音量 +", -1, 0},
	{"voldown", "音量 −", -1, 1},
	{"mute", "静音", -1, 7},
	{"play", "播放 / 暂停", -1, 16},
	{"next", "下一曲", -1, 17},
	{"prev", "上一曲", -1, 18},
	{actionKey, "自定义按键…", -1, -1},
}

func presetByID(id string) (preset, bool) {
	for _, p := range presets {
		if p.id == id {
			return p, true
		}
	}
	return preset{}, false
}

func presetByLabel(label string) (preset, bool) {
	for _, p := range presets {
		if p.label == label {
			return p, true
		}
	}
	return preset{}, false
}

// binding is what one button does: a preset id, or actionKey/actionCustom with an accelerator.
type binding struct {
	Action   string `json:"action"`
	Shortcut string `json:"shortcut,omitempty"` // accelerator, for actionKey and actionCustom
}

type keymap map[string]binding // by button name, readable in the JSON file

func defaultKeymap() keymap {
	return keymap{
		"上": {Action: "up"}, "下": {Action: "down"}, "左": {Action: "left"}, "右": {Action: "right"},
		"确定": {Action: "return"}, "返回": {Action: "escape"}, "主页": {Action: "home"},
		"菜单": {Action: actionNone}, "电源": {Action: actionNone},
		"音量+": {Action: "volup"}, "音量-": {Action: "voldown"},
		// The voice key also opens the mic on the phone side; by default it sends nothing here.
		"语音": {Action: actionNone},
	}
}

func (k keymap) clone() keymap {
	c := make(keymap, len(k))
	for n, b := range k {
		c[n] = b
	}
	return c
}

func keymapPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "mirc", "keymap.json")
}

// loadKeymap reads the saved mapping over the defaults; unknown entries are ignored.
func loadKeymap() (keymap, error) {
	m := defaultKeymap()
	b, err := os.ReadFile(keymapPath())
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	var saved keymap
	if err := json.Unmarshal(b, &saved); err != nil {
		return m, fmt.Errorf("%s 格式错误：%w", keymapPath(), err)
	}
	for name, bd := range saved {
		if _, ok := m[name]; !ok {
			continue
		}
		if bd.Action == actionCustom {
			bd.Action = actionKey
		}
		if _, ok := presetByID(bd.Action); !ok || (dictationFor(bd.Action) != dictationNone && name != "语音") {
			continue
		}
		m[name] = bd
	}
	return m, nil
}

func saveKeymap(m keymap) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return saveConfig(keymapPath(), append(b, '\n'))
}

func saveConfig(p string, data []byte) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(p)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), p)
}

// ---------- resolving a binding to an event ----------

// macAction is what a press sends: a key with modifier flags, or a media key.
type macAction struct {
	key   int    // virtual key code, or -1
	flags uint64 // CGEventFlags for key
	nx    int    // media key, or -1
	hold  uint64 // modifier flags held while the button is down (key and nx are -1)
	desc  string
}

func (a macAction) none() bool { return a.key < 0 && a.nx < 0 && a.hold == 0 }

const (
	flagShift   = 0x00020000
	flagControl = 0x00040000
	flagOption  = 0x00080000
	flagCommand = 0x00100000
)

// Accelerator key names (as MyGo writes them) to macOS virtual key codes (ANSI layout).
var acceleratorKeys = map[string]int{
	"A": 0, "S": 1, "D": 2, "F": 3, "H": 4, "G": 5, "Z": 6, "X": 7, "C": 8, "V": 9,
	"B": 11, "Q": 12, "W": 13, "E": 14, "R": 15, "Y": 16, "T": 17, "1": 18, "2": 19,
	"3": 20, "4": 21, "6": 22, "5": 23, "=": 24, "9": 25, "7": 26, "-": 27, "8": 28,
	"0": 29, "]": 30, "O": 31, "U": 32, "[": 33, "I": 34, "P": 35, "L": 37, "J": 38,
	"'": 39, "K": 40, ";": 41, "\\": 42, ",": 43, "/": 44, "N": 45, "M": 46, ".": 47,
	"`": 50, "Plus": 24, "Minus": 27,
	"Enter": 36, "Return": 36, "Tab": 48, "Space": 49, "Backspace": 51, "Escape": 53, "Esc": 53,
	"Delete": 117, "Home": 115, "End": 119, "PageUp": 116, "PageDown": 121,
	"Left": 123, "Right": 124, "Down": 125, "Up": 126,
	"F1": 122, "F2": 120, "F3": 99, "F4": 118, "F5": 96, "F6": 97, "F7": 98, "F8": 100,
	"F9": 101, "F10": 109, "F11": 103, "F12": 111,
}

func modifierFlag(name string) (uint64, bool) {
	switch strings.ToLower(name) {
	case "super", "cmd", "command", "cmdorctrl", "commandorcontrol", "meta":
		return flagCommand, true
	case "ctrl", "control":
		return flagControl, true
	case "alt", "option":
		return flagOption, true
	case "shift":
		return flagShift, true
	}
	return 0, false
}

// parseAccelerator turns "Super+Shift+K" into a key code and flags.
func parseAccelerator(acc string) (macAction, error) {
	parts := strings.Split(acc, "+")
	if len(parts) == 0 || acc == "" {
		return macAction{}, fmt.Errorf("空快捷键")
	}
	a := macAction{key: -1, nx: -1, desc: acc}
	last := parts[len(parts)-1]
	_, lastIsMod := modifierFlag(last)
	n := len(parts) - 1
	if lastIsMod {
		n = len(parts) // modifiers only: hold them
	}
	var mods uint64
	for _, p := range parts[:n] {
		f, ok := modifierFlag(p)
		if !ok {
			return macAction{}, fmt.Errorf("未知修饰键 %q", p)
		}
		mods |= f
	}
	if lastIsMod {
		a.hold = mods
		return a, nil
	}
	a.flags = mods
	code, ok := acceleratorKeys[last]
	if !ok {
		code, ok = acceleratorKeys[strings.ToUpper(last)]
	}
	if !ok {
		return macAction{}, fmt.Errorf("不支持的按键 %q", last)
	}
	a.key = code
	return a, nil
}

func resolve(b binding) macAction {
	if b.Action == actionKey || b.Action == actionCustom {
		a, err := parseAccelerator(b.Shortcut)
		if err != nil {
			return macAction{key: -1, nx: -1}
		}
		return a
	}
	p, ok := presetByID(b.Action)
	if !ok {
		return macAction{key: -1, nx: -1}
	}
	return macAction{key: p.mac, nx: p.nx, desc: p.label}
}

// ---------- the live mapping the network goroutine reads ----------

type mapper struct {
	mu      sync.Mutex
	dictate dictationMode
	actions map[byte]macAction
	held    map[byte]macAction // what each held button sent, so its release matches
}

func newMapper(m keymap) *mapper {
	mp := &mapper{held: map[byte]macAction{}}
	mp.set(m)
	return mp
}

func (mp *mapper) set(m keymap) {
	acts := map[byte]macAction{}
	for _, b := range remoteButtons {
		acts[b.usage] = resolve(m[b.name])
	}
	mp.mu.Lock()
	mp.actions = acts
	mp.dictate = dictationFor(m["语音"].Action)
	mp.mu.Unlock()
}

func (mp *mapper) dictating() dictationMode {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	return mp.dictate
}

// event returns what to send for a press or release of button u.
func (mp *mapper) event(u byte, down bool) macAction {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	if down {
		a, ok := mp.actions[u]
		if !ok {
			a = macAction{key: -1, nx: -1}
		}
		mp.held[u] = a
		return a
	}
	a, ok := mp.held[u]
	if !ok {
		return macAction{key: -1, nx: -1}
	}
	delete(mp.held, u)
	return a
}
