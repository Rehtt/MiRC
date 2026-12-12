package main

import (
	"slices"
	"testing"
)

func TestSplitWake(t *testing.T) {
	for _, tc := range []struct {
		text  string
		rest  string
		wake  bool
		maybe bool
	}{
		{"嘿Siri，打开备忘录", "打开备忘录", true, false},
		{"嘿 siri 打开备忘录", "打开备忘录", true, false},
		{"Hey Siri, what time is it", "what time is it", true, false},
		{"黑Siri今天天气", "今天天气", true, false},
		{" 嗨、S.i.R.i。！？ Go，Home！", "Go，Home！", true, false},
		{"HI\tSiri!", "", true, false},
		{"嘿", "", false, true},
		{"Hey S", "", false, true},
		{"", "", false, true},
		{"，。 ", "", false, true},
		{"你好", "", false, false},
		{"嘿嘿", "", false, false},
		{"你好，嘿Siri", "", false, false},
	} {
		rest, wake, maybe := splitWake(tc.text)
		if rest != tc.rest || wake != tc.wake || maybe != tc.maybe {
			t.Errorf("splitWake(%q) = (%q, %t, %t)", tc.text, rest, wake, maybe)
		}
	}
}

func TestWakeTyping(t *testing.T) {
	oldLaunch, oldReturn := launchSiri, postReturn
	defer func() { launchSiri, postReturn = oldLaunch, oldReturn }()

	for _, tc := range []struct {
		name    string
		results []string
		want    []string
		summary string
	}{
		{"stream", []string{"嘿", "嘿Siri", "嘿Siri打开", "嘿Siri打开备忘录"},
			[]string{"launch", "打开", "备忘录", "return"}, "交给 Siri（5 字）"},
		{"normal", []string{"你", "你好"}, []string{"你", "好"}, "识别 2 字"},
		{"prefix", []string{"嘿", "嘿"}, []string{"嘿"}, "识别 1 字"},
		{"wake only", []string{"嘿Siri，"}, []string{"launch"}, "交给 Siri（0 字）"},
		{"final only", []string{"Hi Siri, Hello!"}, []string{"launch", "Hello!", "return"}, "交给 Siri（6 字）"},
		{"rewrite", []string{"嘿Siri打开", "打车"}, []string{"launch", "打开", "backspace", "车", "return"}, "交给 Siri（2 字）"},
		{"stay normal", []string{"嘿嘿", "嘿Siri"}, []string{"嘿嘿", "backspace", "Siri"}, "识别 5 字"},
		{"failure", []string{"嘿Siri打开", "嘿Siri打开备忘录"}, []string{"launch"}, "唤起 Siri 失败"},
		{"dry", []string{"嘿Siri", "嘿Siri打开"}, nil, "识别 7 字"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events []string
			launchSiri = func() bool {
				events = append(events, "launch")
				return tc.name != "failure"
			}
			postReturn = func() { events = append(events, "return") }
			typing := wakeTyping{
				dryKeys: tc.name == "dry",
				typing: liveTyping{
					backspace: func() { events = append(events, "backspace") },
					insert:    func(text string) { events = append(events, text) },
				},
			}
			if tc.name == "dry" {
				typing.onWake = func() { t.Fatal("switched microphone in dry mode") }
			}
			var summary string
			for i, text := range tc.results {
				final := i == len(tc.results)-1
				summary = typing.update(text, final)
				if !final && slices.Contains(events, "return") {
					t.Fatal("submitted before final result")
				}
			}
			if !slices.Equal(events, tc.want) || summary != tc.summary {
				t.Fatalf("events = %q, summary = %q", events, summary)
			}
		})
	}
}
