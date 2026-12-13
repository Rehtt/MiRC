package main

import (
	"bytes"
	"testing"
)

func TestHIDMapPacket(t *testing.T) {
	m := defaultKeymap()
	m["菜单"] = binding{Action: actionKey, Shortcut: "Super+Shift+K"}
	m["电源"] = binding{Action: actionKey, Shortcut: "Ctrl+Alt"}
	m["语音"] = binding{Action: actionDictate}
	got, err := hidMapPacket(m, 9)
	want := []byte{
		5, 9,
		0x52, 0, 0x52, 0, 0x51, 0, 0x51, 0, 0x50, 0, 0x50, 0, 0x4F, 0, 0x4F, 0,
		0x28, 0, 0x28, 0, 0xF1, 0, 0x29, 0, 0x4A, 0, 0x4A, 0, 0x65, 10, 0x0E, 0,
		0x80, 0, 0, 0xE9, 0x81, 0, 0, 0xEA, 0x66, 5, 0, 0, 0x3E, 0, 0, 0,
	}
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("packet %x, err %v", got, err)
	}
	for name, code := range acceleratorKeys {
		if hidKeys[code] == 0 {
			t.Errorf("missing HID key %s", name)
		}
	}
	for _, p := range presets {
		if p.id == actionKey {
			continue
		}
		m["语音"] = binding{Action: p.id}
		if _, err := hidMapPacket(m, 1); err != nil {
			t.Errorf("%s: %v", p.id, err)
		}
	}
}

func TestBoardWriteConfirmation(t *testing.T) {
	var w boardWriter
	m := defaultKeymap()
	if w.write(m, nil) == nil {
		t.Fatal("accepted offline write")
	}
	for _, peer := range []string{"MiRC HFP", "MiRC Relay"} {
		w.connect(peer)
		err := w.write(m, func(target string, p []byte) {
			if target != peer || len(p) != 50 {
				t.Fatal("incorrect target or packet")
			}
			w.ack(p[1]-1, 2) // stale failure
			w.ack(p[1], 0)
		})
		if err != nil {
			t.Fatal(err)
		}
		if w.write(m, func(_ string, p []byte) { w.ack(p[1], 2) }) == nil {
			t.Fatal("ignored NVS error")
		}
		if w.write(m, func(_ string, p []byte) { w.connect("") }) == nil {
			t.Fatal("ignored disconnect")
		}
	}
}
