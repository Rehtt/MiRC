package main

import (
	"bytes"
	"errors"
	"net"
	"slices"
	"testing"
)

// The first byte after the sync word stands in for the decoded sample value.
type testDecoder struct{}

func (testDecoder) reset() {}
func (testDecoder) decode(frame []byte, out []int16) ([]int16, error) {
	if frame[1] == 0xff {
		return nil, errors.New("bad test frame")
	}
	for range frameSamples {
		out = append(out, int16(frame[1]))
	}
	return out, nil
}

type phoneFrames struct{ bytes.Buffer }

func (p *phoneFrames) frame(kind byte, body []byte) {
	p.Write([]byte{kind, 0, byte(len(body))})
	p.Write(body)
}

func (p *phoneFrames) audio(seq int, value byte) {
	var report [60]byte
	report[0] = 1
	report[1] = [...]byte{0x08, 0x38, 0xc8, 0xf8}[seq%4]
	report[2], report[3] = 0xad, value
	p.frame(msgAudio, report[:])
}

func TestServeDictation(t *testing.T) {
	m := defaultKeymap()
	m["语音"] = binding{Action: actionDictate}
	mp := newMapper(m)
	out := &jitter{}
	var fake fakeSpeech
	var utterances [][]int16
	var micSamples []int
	srv := server{
		token: "test", dec: testDecoder{}, out: out, dictate: mp.dictating, macSpeech: &fake,
		onSpeech: func(pcm []int16) { utterances = append(utterances, pcm) },
	}
	var presses int
	srv.notify = func(st status) {
		if st.voice {
			presses++
			switch presses {
			case 1:
				mp.set(defaultKeymap()) // This utterance must still be dictated.
			case 2:
				mp.set(m) // This utterance must still go to BlackHole.
			}
		} else if st.connected && presses > 0 {
			micSamples = append(micSamples, len(out.s))
		}
	}

	var phone phoneFrames
	phone.frame(msgHello, []byte("test"))
	phone.frame(msgVoice, []byte{1})
	phone.audio(0, 42)
	phone.frame(msgVoice, []byte{1}) // duplicate press
	// Frame 1 is missing and frame 2 fails to decode.
	phone.audio(2, 0xff)
	for i := 3; i < 40; i++ {
		phone.audio(i, 43)
	}
	phone.frame(msgVoice, []byte{0}) // exactly 0.3 seconds, counting silence
	phone.frame(msgVoice, []byte{1})
	phone.audio(0, 44)
	phone.frame(msgVoice, []byte{0})
	phone.frame(msgVoice, []byte{1})
	for i := range 39 {
		phone.audio(i, 45)
	}
	phone.frame(msgVoice, []byte{0}) // below threshold
	phone.frame(msgVoice, []byte{1})
	for i := range 120*sampleRate/frameSamples + 1 {
		phone.audio(i, 46)
	}
	phone.frame(msgVoice, []byte{0})
	phone.frame(msgVoice, []byte{1})
	for i := range 40 {
		phone.audio(i, 47)
	}
	// Disconnect without releasing the last utterance.
	conn, peer := net.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); srv.serve(conn) }()
	_, err := phone.WriteTo(peer)
	peer.Close()
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 0 {
		t.Errorf("unexpected system recognition calls: %v", fake.calls)
	}
	if !slices.Equal(micSamples, []int{0, frameSamples, frameSamples, frameSamples}) {
		t.Errorf("BlackHole sample counts after key releases = %v", micSamples)
	}
	if len(utterances) != 2 || len(utterances[0]) != 4800 || len(utterances[1]) != 1920000 {
		var lengths []int
		for _, pcm := range utterances {
			lengths = append(lengths, len(pcm))
		}
		t.Fatalf("utterance lengths = %v", lengths)
	}
	for i, sample := range utterances[0] {
		want := int16(43)
		switch i / frameSamples {
		case 0:
			want = 42
		case 1, 2:
			want = 0
		}
		if sample != want {
			t.Fatalf("first utterance[%d] = %d, want %d", i, sample, want)
		}
	}
	if utterances[1][0] != 46 {
		t.Error("short utterance carried over to the next recording")
	}
}

type fakeSpeech struct {
	mic     bool
	calls   []string
	samples []int16
}

func (f *fakeSpeech) start() {
	f.mic = false
	f.calls = append(f.calls, "start")
}
func (f *fakeSpeech) toMic() bool { return f.mic }
func (f *fakeSpeech) add(pcm []int16) {
	f.calls = append(f.calls, "add")
	f.samples = append(f.samples, pcm...)
}
func (f *fakeSpeech) end()    { f.calls = append(f.calls, "end") }
func (f *fakeSpeech) cancel() { f.calls = append(f.calls, "cancel") }

func TestVoiceWithoutAudioOutput(t *testing.T) {
	var speech fakeSpeech
	var submitted []int16
	mode := dictationNone
	srv := server{
		dec: testDecoder{}, macSpeech: &speech, notify: func(status) {},
		dictate:  func() dictationMode { return mode },
		onSpeech: func(pcm []int16) { submitted = pcm },
	}
	// A missing virtual microphone must not affect either recognition path.
	v := voiceStream{s: &srv}
	v.setActive(true)
	v.push([]int16{1})
	v.setActive(false)
	mode = dictationMac
	v.setActive(true)
	v.push([]int16{2})
	speech.mic = true // Siri takes over the system microphone.
	v.push([]int16{3})
	v.setActive(false)
	if !slices.Equal(speech.samples, []int16{2}) {
		t.Fatalf("system recognition received %v", speech.samples)
	}
	mode = dictationDeepSeek
	v.setActive(true)
	pcm := slices.Repeat([]int16{4}, sampleRate/2)
	v.push(pcm)
	v.setActive(false)
	if !slices.Equal(submitted, pcm) {
		t.Fatal("missing speech samples without an output device")
	}
}

func TestMacSpeechMicRouting(t *testing.T) {
	var fake fakeSpeech
	out := &jitter{}
	v := voiceStream{s: &server{
		dec: testDecoder{}, out: out, macSpeech: &fake,
		dictate: func() dictationMode { return dictationMac },
		notify:  func(status) {},
	}}
	before := slices.Repeat([]int16{11}, frameSamples)
	after := slices.Repeat([]int16{12}, frameSamples)
	v.setActive(true)
	v.push(before)
	fake.mic = true
	v.push(after)
	v.setActive(false)
	if !slices.Equal(fake.samples, before) || !slices.Equal(out.s, after) {
		t.Fatal("frames sent to the wrong output")
	}
	if !slices.Equal(fake.calls, []string{"start", "add", "end"}) {
		t.Fatalf("speech calls = %v", fake.calls)
	}
}

func TestServeMacSpeech(t *testing.T) {
	var fake fakeSpeech
	out := &jitter{}
	mode := dictationMac
	srv := server{
		token: "test", dec: testDecoder{}, out: out, macSpeech: &fake,
		dictate: func() dictationMode { return mode },
		notify: func(st status) {
			if len(out.s) != 0 {
				t.Error("system dictation reached BlackHole")
			}
			if st.voice {
				mode = dictationNone // changing settings must not reroute this utterance
			} else {
				mode = dictationMac
			}
		},
	}
	var phone phoneFrames
	phone.frame(msgHello, []byte("test"))
	phone.frame(msgVoice, []byte{1})
	phone.audio(0, 11)
	phone.frame(msgVoice, []byte{1})
	phone.audio(2, 0xff) // one missing and one undecodable
	phone.audio(3, 12)
	phone.frame(msgVoice, []byte{0})
	phone.frame(msgVoice, []byte{0})
	phone.audio(0, 13) // outside a press
	phone.frame(msgVoice, []byte{1})
	phone.audio(0, 14)
	conn, peer := net.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); srv.serve(conn) }()
	_, err := phone.WriteTo(peer)
	peer.Close()
	<-done
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"start", "add", "add", "add", "add", "end", "start", "add", "cancel"}
	if !slices.Equal(fake.calls, want) {
		t.Fatalf("speech calls = %v, want %v", fake.calls, want)
	}
	var samples []int16
	for _, value := range []int16{11, 0, 0, 12, 14} {
		samples = append(samples, slices.Repeat([]int16{value}, frameSamples)...)
	}
	if !slices.Equal(fake.samples, samples) {
		t.Error("wrong PCM or missing silence fills")
	}
}

// BLE type bytes differ from TCP. One notification can hold several audio
// frames, including a partial final batch before key-up.
func TestRemoteBattery(t *testing.T) {
	for _, peer := range []string{"MiRC Relay", "MiRC HFP"} {
		var levels []int
		srv := server{notify: func(st status) {
			levels = append(levels, st.battery)
		}}
		packets := make(chan []byte, 8)
		for _, packet := range [][]byte{{6, 100}, {6, 101}, {6, 42, 1}, {6, 0}, {6, 0xff}, {6, 75}, nil} {
			packets <- packet
		}
		srv.serveRelay(peer, packets)
		if !slices.Equal(levels, []int{-1, 100, 0, -1, 75, -1}) {
			t.Errorf("%s battery updates: %v", peer, levels)
		}
	}
}

func TestRelayBatchAndDisconnect(t *testing.T) {
	var speech fakeSpeech
	var keys []bool
	srv := server{
		dec: testDecoder{}, out: &jitter{}, macSpeech: &speech,
		dictate: func() dictationMode { return dictationMac },
		notify:  func(status) {},
		keyFn: func(u byte, down bool) {
			if u != 0x52 {
				t.Errorf("unexpected key %x", u)
			}
			keys = append(keys, down)
		},
	}
	packets := make(chan []byte, 8)
	packets <- []byte{1, 0, 0, 0x52, 0, 0, 0, 0, 0}
	packets <- []byte{2, 1}
	packets <- []byte{3, 1, 2} // malformed
	batch := []byte{3}
	for i, seq := range []byte{0x08, 0x38, 0xc8, 0xf8, 0x08} {
		var frame [60]byte
		frame[0], frame[1], frame[2], frame[3] = 1, seq, 0xad, byte(i+1)
		batch = append(batch, frame[:]...)
		if i == 3 {
			packets <- batch
			batch = []byte{3}
		}
	}
	packets <- batch
	packets <- []byte{2, 0}
	packets <- nil // disconnect with the direction key held
	srv.serveRelay("MiRC Relay", packets)
	if srv.ble || srv.st.connected || !slices.Equal(keys, []bool{true, false}) {
		t.Fatalf("disconnect did not release session and keys: %v", keys)
	}
	if len(speech.samples) != 5*frameSamples {
		t.Fatalf("received %d samples", len(speech.samples))
	}
	for i, sample := range speech.samples {
		if sample != int16(i/frameSamples+1) {
			t.Fatalf("sample %d = %d", i, sample)
		}
	}
}
