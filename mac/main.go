// MiRC Receiver accepts Xiaomi remote input from MiRC HFP over classic Bluetooth,
// MiRC Relay over BLE, or Android over Wi-Fi. It maps keys to macOS events and
// decodes voice for BlackHole 2ch, DeepSeek or macOS dictation.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

func loadToken() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".config", "mirc")
	path := filepath.Join(dir, "token")
	if b, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	raw := make([]byte, 8)
	rand.Read(raw)
	t := hex.EncodeToString(raw)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return t, os.WriteFile(path, []byte(t+"\n"), 0o600)
}

func localAddrs() []string {
	var out []string
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, n.IP.String())
			}
		}
	}
	return out
}

// trayIcon draws a remote: a rounded bar with a round button, black on transparent.
func trayIcon(filled bool) []byte {
	const w, h = 32, 32
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	ink := color.NRGBA{0, 0, 0, 255}
	for y := 2; y < 30; y++ {
		for x := 10; x < 22; x++ {
			corner := (y < 5 || y > 26) && (x < 12 || x > 19)
			edge := x < 12 || x > 19 || y < 4 || y > 27
			dx, dy := float64(x)-15.5, float64(y)-10.5
			button := dx*dx+dy*dy <= 9
			if corner {
				continue
			}
			if edge || filled || button {
				img.Set(x, y, ink)
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func main() {
	device := flag.String("device", "BlackHole", "音频转发设备名称包含的文字，留空关闭转发")
	hfpOnly := flag.Bool("hfp-only", false, "只接管原版 ESP32 的 MiRC HFP，不监听 TCP")
	dryKeys := flag.Bool("dry-keys", false, "只记录按键，不发送到系统（测试用）")
	bleOnly := flag.Bool("ble-only", false, "只接收 MiRC Relay 蓝牙数据，不监听 TCP")
	logFlag := flag.String("log", "", "日志等级 quiet、info 或 debug，覆盖菜单里的设置")
	flag.Parse()
	if *bleOnly && *hfpOnly {
		log.Fatal("不可同时启用 -ble-only 和 -hfp-only")
	}
	localOnly := *bleOnly || *hfpOnly
	if *hfpOnly || (!*bleOnly && hfpEnabled()) {
		startHFP()
	} else if *bleOnly || relayEnabled() {
		startRelay()
	}
	setLogLevel(loadLogLevel())
	if l, ok := levelByID(*logFlag); ok {
		setLogLevel(l)
	}
	// A packaged app's stderr goes nowhere; keep a log file too.
	if home, err := os.UserHomeDir(); err == nil {
		if f, err := os.OpenFile(filepath.Join(home, "Library", "Logs", "MiRC Receiver.log"),
			os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			log.SetOutput(io.MultiWriter(os.Stderr, f))
		}
	}

	var token string
	if !localOnly {
		var err error
		token, err = loadToken()
		if err != nil {
			log.Fatal("令牌:", err)
		}
	}
	for _, load := range []func() error{loadFFmpeg, loadAudio, loadKeys} {
		if err := load(); err != nil {
			log.Fatal(err)
		}
	}
	dec, err := newDecoder()
	if err != nil {
		log.Fatal(err)
	}
	var out *jitter
	outputLabel := "音频转发未启用"
	if name := strings.TrimSpace(*device); name != "" {
		buffer := &jitter{}
		if devName, err := startOutput(name, buffer); err != nil {
			logInfo("跳过音频转发：%v", err)
		} else {
			out = buffer
			outputLabel = "音频转发至 " + devName
		}
	}
	trusted := axIsProcessTrusted()
	logInfo("%s，辅助功能权限 %v", outputLabel, trusted)

	current, err := loadKeymap()
	if err != nil {
		log.Println("读取按键映射失败，使用默认：", err)
	}
	keys := newMapper(current)
	apiKey, err := loadDeepSeekKey()
	if err != nil {
		log.Println("读取 DeepSeek 密钥失败：", err)
	}
	asr := &asrClient{baseURL: "https://api.deepseek.com", key: apiKey}
	prefs := newSettings(func(m keymap, key string) {
		current = m.clone()
		asr.setKey(key)
		keys.set(m)
	})

	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	// Closing the settings window must not quit the menu bar app.
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() {
		stateItem := &mygo.MenuItem{ID: "state", Label: "等待连接", Disabled: true}
		batteryItem := &mygo.MenuItem{ID: "battery", Label: "遥控器电量未知", Disabled: true, Hidden: true}
		var relayItem, hfpItem *mygo.MenuItem
		relayItem = &mygo.MenuItem{Label: "启用 MiRC Relay 蓝牙中继", Type: mygo.MenuItemCheckbox,
			Checked: relayEnabled() && !hfpEnabled(),
			Click: func(it *mygo.MenuItem, _ *mygo.Window) {
				if it.IsChecked() && hfpItem.IsChecked() {
					setHFPEnabled(false)
					hfpItem.SetChecked(false)
				}
				setRelayEnabled(it.IsChecked())
			}}
		hfpItem = &mygo.MenuItem{Label: "接管 MiRC HFP 按键和语音", Type: mygo.MenuItemCheckbox,
			Checked: hfpEnabled(),
			Click: func(it *mygo.MenuItem, _ *mygo.Window) {
				if it.IsChecked() && relayItem.IsChecked() {
					setRelayEnabled(false)
					relayItem.SetChecked(false)
				}
				setHFPEnabled(it.IsChecked())
			}}
		keyItem := &mygo.MenuItem{ID: "key", Label: "最近按键：无", Disabled: true}
		voiceItem := &mygo.MenuItem{ID: "voice", Label: "最近语音：无", Disabled: true}
		items := []*mygo.MenuItem{
			stateItem, batteryItem, keyItem, voiceItem,
			mygo.Separator(),
			{Label: outputLabel, Disabled: true},
		}
		if !localOnly {
			addr := strings.Join(localAddrs(), ", ")
			if addr == "" {
				addr = "未联网"
			}
			items = append(items, hfpItem, relayItem,
				&mygo.MenuItem{Label: fmt.Sprintf("地址 %s:%d", addr, port), Disabled: true},
				&mygo.MenuItem{Label: "令牌 " + token, Subtitle: "点击复制", Click: func(*mygo.MenuItem, *mygo.Window) {
					mygo.Clipboard.WriteText(token)
				}})
		}
		// The grant takes effect for a running process, so check again until it arrives.
		axItem := &mygo.MenuItem{Label: "未获得辅助功能权限，按键无效", Subtitle: "点击打开设置",
			Hidden: trusted,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility")
			}}
		items = append(items, axItem)
		go func() {
			for !axIsProcessTrusted() {
				time.Sleep(2 * time.Second)
			}
			if !trusted {
				logInfo("已获得辅助功能权限")
				axItem.SetVisible(false)
			}
		}()
		var levelItems []*mygo.MenuItem
		for i, l := range logLevels {
			i := i
			levelItems = append(levelItems, &mygo.MenuItem{Label: l.label, Type: mygo.MenuItemRadio,
				Checked: int(curLevel.Load()) == i,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					setLogLevel(i)
					if err := saveLogLevel(i); err != nil {
						log.Println("保存日志等级失败：", err)
					}
				}})
		}
		items = append(items, mygo.Separator(),
			&mygo.MenuItem{Label: "日志", Submenu: levelItems},
			&mygo.MenuItem{Label: "按键映射…", Accelerator: "CmdOrCtrl+,", Click: func(*mygo.MenuItem, *mygo.Window) {
				prefs.open(current, asr.apiKey())
			}},
			&mygo.MenuItem{Role: mygo.RoleQuit})

		idle, active := trayIcon(false), trayIcon(true)
		tray, err := mygo.NewTray(mygo.TrayOptions{
			ID: "mirc", Icon: idle, IconIsTemplate: true, ToolTip: "小米遥控器", Menu: mygo.NewMenu(items),
		})
		if err != nil {
			log.Fatal("菜单栏图标:", err)
		}

		speech := make(chan []int16, 8)
		srv := &server{token: token, dec: dec, out: out, dictate: keys.dictating,
			onSpeech: func(pcm []int16) { speech <- pcm },
		}
		typing := wakeTyping{
			typing:  liveTyping{backspace: postBackspace, insert: typeText},
			dryKeys: *dryKeys,
		}
		srv.macSpeech = &macSpeech{update: srv.update, typing: typing}
		rep := newRepeater(postAction, systemRepeatDelay, systemRepeatInterval)
		srv.keyFn = func(u byte, down bool) {
			a := keys.event(u, down)
			if a.none() {
				return
			}
			if *dryKeys {
				logDebug("  -> %s（未发送）", a.desc)
				return
			}
			rep.event(u, a, down)
		}
		srv.notify = func(st status) {
			bt := st.connected && (st.peer == "MiRC HFP" || st.peer == "MiRC Relay")
			batteryItem.SetVisible(bt)
			if bt && st.battery >= 0 {
				batteryItem.SetLabel(fmt.Sprintf("遥控器电量 %d%%", st.battery))
			} else {
				batteryItem.SetLabel("遥控器电量未知")
			}
			switch {
			case st.connected && st.voice:
				stateItem.SetLabel("正在收音 " + st.peer)
				tray.SetTitle("●")
			case st.connected:
				stateItem.SetLabel("已连接 " + st.peer)
				tray.SetTitle("")
			default:
				stateItem.SetLabel("等待连接")
				tray.SetTitle("")
			}
			if st.connected {
				tray.SetIcon(active, true)
			} else {
				tray.SetIcon(idle, true)
			}
			if st.lastKey != "" {
				keyItem.SetLabel("最近按键：" + st.lastKey)
			}
			if st.recognizing || st.macRecognizing > 0 {
				voiceItem.SetLabel("正在识别…")
			} else if st.lastVoice != "" {
				voiceItem.SetLabel("最近语音：" + st.lastVoice)
			} else {
				voiceItem.SetLabel("最近语音：无")
			}
		}
		go srv.runASR(asr, speech, typing.typeResult)
		if !localOnly {
			if err := srv.listen(); err != nil {
				log.Fatal("监听失败:", err)
			}
			logInfo("监听端口 %d，地址 %v", port, localAddrs())
		}
		go srv.runRelay()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
