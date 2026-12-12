package main

import (
	"slices"
	"testing"
)

func TestSpeechResults(t *testing.T) {
	for _, tc := range []struct {
		name string
		last speechResult
		want string
	}{
		{"final", speechResult{text: "你好😀", final: true}, "识别 3 字"},
		{"error", speechResult{failure: "识别失败（系统错误 1）"}, "识别失败（系统错误 1）"},
		{"disconnect", speechResult{text: "迟到", final: true}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stop := make(chan struct{})
			var chunks []string
			u := speechUtterance{
				// No audio events, so the result loop needs no native objects.
				audio: make(chan [frameSamples]int16),
				stop:  stop,
				typing: wakeTyping{typing: liveTyping{
					backspace: func() { t.Fatal("unexpected backspace") },
					insert: func(text string) {
						chunks = append(chunks, text)
						if tc.name == "disconnect" {
							close(stop)
						}
					},
				}},
			}
			results := make(chan speechResult, 3)
			results <- speechResult{text: "你好"}
			results <- speechResult{text: "你好😀"}
			results <- tc.last
			summary, finished := u.stream(0, 0, results)
			if summary != tc.want || finished != (tc.name != "disconnect") {
				t.Fatalf("summary = %q, finished = %t", summary, finished)
			}
			want := []string{"你好", "😀"}
			if tc.name == "disconnect" {
				want = want[:1]
			}
			if !slices.Equal(chunks, want) {
				t.Fatal("partial text lost or late result applied")
			}
		})
	}
}

func TestDisconnectDuringSiriLaunch(t *testing.T) {
	oldLaunch, oldReturn := launchSiri, postReturn
	defer func() { launchSiri, postReturn = oldLaunch, oldReturn }()
	stop := make(chan struct{})
	launchSiri = func() bool {
		close(stop)
		return true
	}
	postReturn = func() { t.Fatal("submitted after disconnect") }
	u := speechUtterance{
		audio: make(chan [frameSamples]int16),
		stop:  stop,
		typing: wakeTyping{typing: liveTyping{
			insert: func(string) { t.Fatal("typed after disconnect") },
		}},
	}
	results := make(chan speechResult, 1)
	results <- speechResult{text: "嘿Siri打开备忘录", final: true}
	if summary, _ := u.stream(0, 0, results); summary != "" {
		t.Fatalf("summary after disconnect = %q", summary)
	}
}

func TestSpeechMicWake(t *testing.T) {
	oldLaunch, oldReturn := launchSiri, postReturn
	defer func() { launchSiri, postReturn = oldLaunch, oldReturn }()
	postReturn = func() { t.Fatal("submitted text on the microphone route") }
	for _, tc := range []struct {
		name   string
		opened bool
		last   speechResult
		want   string
	}{
		{"final", true, speechResult{text: "嘿Siri打开", final: true}, "已唤起 Siri"},
		{"recognizer error", true, speechResult{failure: speechUnavailable}, "已唤起 Siri"},
		{"launch error", false, speechResult{text: "打开", final: true}, "唤起 Siri 失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &speechUtterance{audio: make(chan [frameSamples]int16)}
			u.typing.typing = liveTyping{
				backspace: func() { t.Fatal("backspaced on the microphone route") },
				insert:    func(string) { t.Fatal("typed on the microphone route") },
			}
			m := macSpeech{current: u}
			calls := 0
			launchSiri = func() bool {
				calls++
				if !m.toMic() {
					t.Fatal("Siri opened before switching audio")
				}
				return tc.opened
			}
			results := make(chan speechResult, 3)
			results <- speechResult{text: "嘿"}
			results <- speechResult{text: "嘿Siri"}
			results <- tc.last
			summary, finished := u.stream(0, 0, results)
			if calls != 1 || !finished || summary != tc.want {
				t.Fatalf("launches = %d, finished = %t, summary = %q", calls, finished, summary)
			}
		})
	}
}

func TestMacSpeechMicPerPress(t *testing.T) {
	m := macSpeech{stop: make(chan struct{}), update: func(func(*status)) {}}
	close(m.stop) // Exercise start without opening a native recognition task.
	m.start()
	previous := m.current
	m.end()
	m.start()
	previous.toMic.Store(true)
	if m.toMic() {
		t.Error("previous utterance rerouted the new press")
	}
	m.end()
	<-m.done
}
