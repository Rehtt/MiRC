package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework CoreBluetooth -framework Foundation
int relayEnabled(void);
void startRelay(void);
void setRelayEnabled(int enabled);
*/
import "C"

import (
	"log"
	"net"
	"unsafe"
)

// CoreBluetooth delivers these callbacks in order on a dedicated serial queue.
// Copy NSData before returning. A nil packet marks the end of a subscription.
var relayPackets = make(chan []byte, 64)

//export relayPacket
func relayPacket(data unsafe.Pointer, size C.int) {
	if data == nil {
		relayPackets <- nil
		return
	}
	relayPackets <- C.GoBytes(data, size)
}

//export relayError
func relayError(reason *C.char) {
	log.Print("MiRC Relay：", C.GoString(reason))
}

func relayEnabled() bool { return C.relayEnabled() != 0 }

func startRelay() { C.startRelay() }

func setRelayEnabled(enabled bool) {
	if enabled {
		C.setRelayEnabled(1)
	} else {
		C.setRelayEnabled(0)
	}
}

func (s *server) runRelay() {
	for {
		// An empty packet marks the acknowledged HID takeover.
		if packet := <-relayPackets; packet == nil || len(packet) != 0 {
			continue
		}
		s.serveRelay(relayPackets)
	}
}

func (s *server) serveRelay(packets <-chan []byte) {
	// The phone retries TCP automatically. Don't let it interrupt a BLE session.
	s.mu.Lock()
	s.ble = true
	if s.current != nil {
		s.current.Close()
		s.current = nil
	}
	s.mu.Unlock()

	s.session.Lock()
	defer s.session.Unlock()
	var audio []byte
	s.receive("MiRC Relay", func() (byte, []byte, error) {
		for len(audio) == 0 {
			packet := <-packets
			if packet == nil {
				return 0, nil, net.ErrClosed
			}
			if len(packet) < 2 {
				continue
			}
			body := packet[1:]
			switch packet[0] {
			case 1:
				return msgKey, body, nil
			case 2:
				return msgVoice, body, nil
			case 3:
				if len(body)%60 == 0 {
					audio = body
				}
			}
		}
		frame := audio[:60]
		audio = audio[60:]
		return msgAudio, frame, nil
	})
	s.mu.Lock()
	s.ble = false
	s.mu.Unlock()
}
