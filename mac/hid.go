package main

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// ANSI virtual key codes (see acceleratorKeys) indexed by HID keyboard usage.
var hidKeys = func() map[int]byte {
	codes := []int{
		0, 11, 8, 2, 14, 3, 5, 4, 34, 38, 40, 37, 46, // A–M
		45, 31, 35, 12, 15, 1, 17, 32, 9, 13, 7, 16, 6, // N–Z
		18, 19, 20, 21, 23, 22, 26, 28, 25, 29, // 1–9, 0
		36, 53, 51, 48, 49, // Return, Esc, Backspace, Tab, Space
		27, 24, 33, 30, 42, -1, 41, 39, 50, 43, 47, 44, -1, // punctuation, Caps Lock
		122, 120, 99, 118, 96, 97, 98, 100, 101, 109, 103, 111, // F1–F12
		-1, -1, -1, -1, 115, 116, 117, 119, 121, 124, 123, 125, 126, // Home–Up
	}
	keys := make(map[int]byte)
	for i, code := range codes {
		if code >= 0 {
			keys[code] = byte(i + 4)
		}
	}
	return keys
}()

var hidMedia = map[int]byte{0: 0xE9, 1: 0xEA, 7: 0xE2, 16: 0xCD, 17: 0xB5, 18: 0xB6}

const hidMapWrite = 5

// Encode only HID actions. Speech recognition and credentials stay on the Mac.
func hidMapPacket(m keymap, id byte) ([]byte, error) {
	packet := []byte{hidMapWrite, id}
	for _, button := range remoteButtons {
		b := m[button.name]
		a := resolve(b)
		var mods byte
		for i, flag := range []uint64{flagControl, flagShift, flagOption, flagCommand} {
			if (a.hold|a.flags)&flag != 0 {
				mods |= 1 << i
			}
		}
		key, media := hidKeys[a.key], hidMedia[a.nx]
		if key == 0 && media == 0 && mods == 0 && b.Action != actionNone && dictationFor(b.Action) == dictationNone {
			return nil, fmt.Errorf("%s：无法转换为 HID 按键", button.name)
		}
		packet = append(packet, button.usage, mods, key, media)
	}
	return packet, nil
}

// Only one request can be outstanding. A delayed ACK must not confirm a retry.
type boardWriter struct {
	mu      sync.Mutex
	peer    string
	id      byte
	pending chan error
}

var board boardWriter

func (w *boardWriter) connect(peer string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending != nil {
		w.pending <- errors.New("连接已断开，请检查固件版本后重试")
		w.pending = nil
	}
	w.peer = peer
}

func (w *boardWriter) ack(id, status byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending == nil || w.id != id {
		return
	}
	var err error
	switch status {
	case 0:
	case 2:
		err = errors.New("ESP32 保存失败，请检查 NVS 空间")
	default:
		err = errors.New("ESP32 拒绝映射，请检查固件版本")
	}
	w.pending <- err
	w.pending = nil
}

func (w *boardWriter) write(m keymap, send func(string, []byte)) error {
	w.mu.Lock()
	if w.peer == "" {
		w.mu.Unlock()
		return errors.New("请先接管 MiRC HFP 或连接 MiRC Relay")
	}
	if w.pending != nil {
		w.mu.Unlock()
		return errors.New("正在写入，请稍候")
	}
	w.id++
	packet, err := hidMapPacket(m, w.id)
	if err != nil {
		w.mu.Unlock()
		return err
	}
	done := make(chan error, 1)
	w.pending = done
	peer := w.peer
	w.mu.Unlock()
	send(peer, packet)
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		w.mu.Lock()
		if w.pending == done {
			w.pending = nil
		}
		w.mu.Unlock()
		return errors.New("未收到写入确认，请检查连接和固件版本")
	}
}
