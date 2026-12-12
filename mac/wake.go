package main

import (
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func wakeSeparator(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r)
}

func splitWake(text string) (rest string, wake bool, maybe bool) {
	var prefix strings.Builder
	for i, r := range text {
		if wakeSeparator(r) {
			continue
		}
		prefix.WriteRune(unicode.ToLower(r))
		part := prefix.String()
		maybe = false
		for _, word := range [...]string{"嘿siri", "黑siri", "嗨siri", "heysiri", "hisiri"} {
			if word == part {
				rest = strings.TrimLeftFunc(text[i+utf8.RuneLen(r):], wakeSeparator)
				return rest, true, false
			}
			if strings.HasPrefix(word, part) {
				maybe = true
			}
		}
		if !maybe {
			return "", false, false
		}
	}
	return "", false, true
}

var launchSiri = func() bool {
	if err := exec.Command("open", "-b", "com.apple.siri.launcher").Run(); err != nil {
		log.Println("唤起 Siri 失败：", err)
		return false
	}
	return true
}

type wakeMode int

const (
	wakePending wakeMode = iota
	wakeNormal
	wakeSiri
	wakeFailed
)

type wakeTyping struct {
	typing  liveTyping
	mode    wakeMode
	dryKeys bool
	onWake  func()
	stop    <-chan struct{}
}

// DeepSeek delivers a complete utterance. Start each one with a fresh copy.
func (t wakeTyping) typeResult(text string) string {
	return t.update(text, true)
}

func (t *wakeTyping) update(text string, final bool) string {
	if t.dryKeys {
		if final {
			return fmt.Sprintf("识别 %d 字", utf8.RuneCountInString(text))
		}
		return ""
	}
	if t.mode == wakePending || (t.mode == wakeSiri && t.onWake == nil) {
		rest, wake, maybe := splitWake(text)
		switch {
		case wake:
			if t.mode == wakePending {
				if t.onWake != nil {
					t.onWake()
				}
				t.mode = wakeSiri
				if !launchSiri() {
					t.mode = wakeFailed
				} else if t.onWake == nil && (!final || rest != "") {
					time.Sleep(time.Second) // Wait for the text field.
				}
			}
			text = rest
		case t.mode == wakePending:
			if maybe && !final {
				return ""
			}
			t.mode = wakeNormal
		}
	}
	// The connection may have closed while Siri was opening.
	select {
	case <-t.stop:
		return ""
	default:
	}
	if t.mode == wakeFailed {
		return "唤起 Siri 失败"
	}
	if t.mode == wakeSiri && t.onWake != nil {
		return "已唤起 Siri"
	}
	t.typing.update(text)
	if !final {
		return ""
	}
	n := len(t.typing.typed)
	if t.mode == wakeSiri {
		if n > 0 {
			postReturn()
		}
		return fmt.Sprintf("交给 Siri（%d 字）", n)
	}
	return fmt.Sprintf("识别 %d 字", n)
}
