package main

// TCP server for the Android relay.
//
// Frames: [type u8][len u16 big-endian][payload]
//   0 PING   empty; the phone sends one every second, so 5 s of silence means it is gone
//   1 HELLO  the token, as text; must be the first frame
//   2 KEY    8-byte HID report from handle 0x0034
//   3 AUDIO  60-byte report: 01, H2 sequence byte, 57-byte mSBC frame, 00
//   4 VOICE  1 byte: 1 voice key pressed, 0 released

import (
	"bufio"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"
)

const (
	port      = 47800
	msgPing   = 0
	msgHello  = 1
	msgKey    = 2
	msgAudio  = 3
	msgVoice  = 4
	idleLimit = 5 * time.Second
)

// events the menu bar shows
type status struct {
	connected      bool
	peer           string
	battery        int // remote percentage, -1 if unavailable
	voice          bool
	recognizing    bool
	macRecognizing int
	lastKey        string
	lastVoice      string
}

type audioDecoder interface {
	reset()
	decode(frame []byte, out []int16) ([]int16, error)
}

type server struct {
	token     string
	dec       audioDecoder
	out       *jitter // nil when audio forwarding is unavailable or disabled
	dictate   func() dictationMode
	macSpeech speechSession
	onSpeech  func([]int16)
	keyFn     func(u byte, down bool) // receives every press and release, mapped or not
	notify    func(status)

	session sync.Mutex // held by the active connection, so decoder and key state are never shared
	mu      sync.Mutex
	current net.Conn
	ble     bool
	st      status
}

func (s *server) update(f func(*status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.st)
	// Keep tray updates from the connection and the ASR worker in order.
	s.notify(s.st)
}

func (s *server) listen() error {
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
	if err != nil {
		return err
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				log.Println("accept:", err)
				time.Sleep(time.Second)
				continue
			}
			go s.serve(c)
		}
	}()
	return nil
}

func h2Index(b byte) int {
	switch b {
	case 0x08:
		return 0
	case 0x38:
		return 1
	case 0xC8:
		return 2
	case 0xF8:
		return 3
	}
	return -1
}

type speechSession interface {
	start()
	toMic() bool
	add([]int16)
	end()
	cancel()
}

// Each connection owns its decoder scratch space and chooses a route on key-down.
type voiceStream struct {
	s                         *server
	active                    bool
	mode                      dictationMode
	mac                       speechSession
	frames, lost, bad, expect int
	pcm, speech               []int16
	silence                   [frameSamples]int16
}

func (v *voiceStream) setActive(on bool) {
	if v.active == on {
		return
	}
	v.active = on
	s := v.s
	if on {
		v.mode = dictationNone
		if s.dictate != nil {
			v.mode = s.dictate()
		}
		v.frames, v.lost, v.bad, v.expect = 0, 0, 0, -1
		s.dec.reset()
		logDebug("语音开始")
	} else {
		logInfo("语音结束：%d 帧（%.2f 秒），丢失 %d 帧，异常 %d 帧", v.frames, float64(v.frames)*0.0075, v.lost, v.bad)
	}
	s.update(func(st *status) {
		st.voice = on
		if !on && v.mode != dictationMac {
			st.lastVoice = fmt.Sprintf("%.1f 秒，丢 %d 帧", float64(v.frames)*0.0075, v.lost)
		}
	})
	switch v.mode {
	case dictationMac:
		if on {
			v.mac = s.macSpeech
			v.mac.start()
		} else {
			v.mac.end()
		}
	case dictationDeepSeek:
		if !on {
			if len(v.speech) >= 3*sampleRate/10 {
				s.onSpeech(v.speech)
			}
			v.speech = nil
		}
	}
}

func (v *voiceStream) push(samples []int16) {
	switch v.mode {
	case dictationMac:
		if !v.mac.toMic() {
			v.mac.add(samples)
			return
		}
	case dictationDeepSeek:
		n := min(len(samples), 120*sampleRate-len(v.speech))
		v.speech = append(v.speech, samples[:n]...)
		return
	}
	if v.s.out != nil {
		v.s.out.push(samples)
	}
}

func (v *voiceStream) audio(body []byte) {
	if !v.active {
		return
	}
	idx := h2Index(body[1])
	valid := body[0] == 0x01 && body[2] == 0xAD
	if idx < 0 || (v.mode == dictationNone && !valid) {
		v.bad++
		if v.mode != dictationNone {
			v.push(v.silence[:])
			if v.expect >= 0 {
				v.expect = (v.expect + 1) % 4
			}
		}
		return
	}
	if v.expect >= 0 && idx != v.expect {
		miss := (idx - v.expect + 4) % 4 // more than 3 lost in a row is not visible
		v.lost += miss
		for range miss {
			v.push(v.silence[:])
		}
	}
	v.expect = (idx + 1) % 4
	if !valid {
		v.bad++
		v.push(v.silence[:])
		return
	}
	var err error
	v.pcm, err = v.s.dec.decode(body[2:2+frameBytes], v.pcm[:0])
	if err != nil || len(v.pcm) != frameSamples {
		v.bad++
		v.push(v.silence[:])
	} else {
		v.push(v.pcm)
		v.frames++
	}
}

func (s *server) serve(c net.Conn) {
	defer c.Close()
	if tc, ok := c.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
	}
	r := bufio.NewReader(c)
	read := func() (byte, []byte, error) {
		c.SetReadDeadline(time.Now().Add(idleLimit))
		var hdr [3]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return 0, nil, err
		}
		body := make([]byte, binary.BigEndian.Uint16(hdr[1:]))
		if len(body) > 256 {
			return 0, nil, errors.New("帧太长")
		}
		_, err := io.ReadFull(r, body)
		return hdr[0], body, err
	}

	t, body, err := read()
	if err != nil || t != msgHello || subtle.ConstantTimeCompare(body, []byte(s.token)) != 1 {
		log.Printf("%s 令牌错误，断开", c.RemoteAddr())
		return
	}
	// The newest phone connection wins.
	s.mu.Lock()
	if s.ble {
		s.mu.Unlock()
		return
	}
	if s.current != nil {
		s.current.Close()
	}
	s.current = c
	s.mu.Unlock()
	// Wait for the previous connection to release its keys and flush audio.
	s.session.Lock()
	defer s.session.Unlock()
	s.mu.Lock()
	stale := s.current != c
	s.mu.Unlock()
	if stale { // an even newer phone took over while we waited
		return
	}
	s.receive(c.RemoteAddr().String(), read)
	s.mu.Lock()
	if s.current == c {
		s.current = nil
	}
	s.mu.Unlock()
}

// Both transports own the same decoder, held keys and speech session exclusively.
func (s *server) receive(peer string, read func() (byte, []byte, error)) {
	logInfo("已连接 %s", peer)
	s.update(func(st *status) { st.connected, st.peer, st.battery = true, peer, -1 })

	var keys keyState
	onKey := func(u byte, down bool) {
		logDebug("按键 %s %s", keyName(u), map[bool]string{true: "按下", false: "松开"}[down])
		if down {
			s.update(func(st *status) { st.lastKey = keyName(u) })
		}
		s.keyFn(u, down)
	}
	voice := voiceStream{s: s, pcm: make([]int16, 0, frameSamples*4)}

	defer func() {
		// A final result can still arrive after key-up.
		if voice.mac != nil {
			voice.mac.cancel()
		}
		keys.releaseAll(onKey)
		if s.out != nil {
			s.out.flush()
		}
		s.update(func(st *status) { st.connected, st.voice, st.battery = false, false, -1 })
		logInfo("已断开 %s", peer)
	}()

	for {
		t, body, err := read()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				logInfo("读取: %v", err)
			}
			return
		}
		switch {
		case t == msgPing:
		case t == msgKey && len(body) == 8:
			keys.report(body, onKey)
		case t == msgAudio && len(body) == 60:
			voice.audio(body)
		case t == msgVoice && len(body) == 1 && body[0] <= 1:
			voice.setActive(body[0] == 1)
		}
	}
}
