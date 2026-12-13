package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework CoreBluetooth -framework Foundation -framework IOBluetooth
int relayEnabled(void);
int hfpEnabled(void);
void runHFP(int enabled);
void setHFPEnabled(int enabled);
void startRelay(void);
void setRelayEnabled(int enabled);
void writeRelayMap(void *data, int size);
void writeHFPMap(void *data, int size);
*/
import "C"

import (
	"log"
	"net"
	"unsafe"
)

// BLE and RFCOMM share a serial callback queue. Copy NSData before returning.
// A nil packet marks the end of a Bluetooth session.
var relayPackets = make(chan []byte, 64)

//export relayPacket
func relayPacket(data unsafe.Pointer, size C.int) {
	if data == nil {
		board.connect("")
		relayPackets <- nil
		return
	}
	packet := C.GoBytes(data, size)
	switch {
	case len(packet) == 0:
		board.connect("MiRC Relay")
	case len(packet) == 1 && packet[0] == 4:
		board.connect("MiRC HFP")
	case len(packet) == 3 && packet[0] == hidMapWrite:
		board.ack(packet[1], packet[2])
		return
	}
	relayPackets <- packet
}

func sendHIDMap(peer string, packet []byte) {
	if peer == "MiRC HFP" {
		frame := append([]byte{byte(len(packet))}, packet...)
		C.writeHFPMap(unsafe.Pointer(&frame[0]), C.int(len(frame)))
	} else {
		C.writeRelayMap(unsafe.Pointer(&packet[0]), C.int(len(packet)))
	}
}

//export relayError
func relayError(reason *C.char) {
	log.Print("MiRC Relay：", C.GoString(reason))
}

func relayEnabled() bool { return C.relayEnabled() != 0 }

func hfpEnabled() bool { return C.hfpEnabled() != 0 }

func startHFP() { C.runHFP(1) }

func setHFPEnabled(enabled bool) {
	if enabled {
		C.setHFPEnabled(1)
	} else {
		C.setHFPEnabled(0)
	}
}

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
		// BLE acknowledges with an empty packet. RFCOMM uses the wire ACK.
		packet := <-relayPackets
		switch {
		case packet != nil && len(packet) == 0:
			s.serveRelay("MiRC Relay", relayPackets)
		case len(packet) == 1 && packet[0] == 4:
			s.serveRelay("MiRC HFP", relayPackets)
		}
	}
}

func (s *server) serveRelay(peer string, packets <-chan []byte) {
	// The phone retries TCP automatically. Don't let it interrupt a Bluetooth session.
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
	s.receive(peer, func() (byte, []byte, error) {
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
			case 6:
				if len(body) == 1 && (body[0] <= 100 || body[0] == 0xff) {
					level := int(body[0])
					if level == 0xff {
						level = -1
					} else {
						logInfo("遥控器电量 %d%%", level)
					}
					s.update(func(st *status) { st.battery = level })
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
