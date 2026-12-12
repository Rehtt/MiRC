package main

import (
	"sync"
	"testing"
	"time"
)

type sent struct {
	down, isRepeat bool
}

func newTestRepeater() (*repeater, func() []sent) {
	var mu sync.Mutex
	var got []sent
	r := newRepeater(func(a macAction, down, isRepeat bool) {
		mu.Lock()
		got = append(got, sent{down, isRepeat})
		mu.Unlock()
	}, func() time.Duration { return 40 * time.Millisecond },
		func() time.Duration { return 10 * time.Millisecond })
	return r, func() []sent { mu.Lock(); defer mu.Unlock(); return append([]sent(nil), got...) }
}

func TestRepeatSingleKey(t *testing.T) {
	r, got := newTestRepeater()
	arrow := macAction{key: 126, nx: -1}
	r.event(1, arrow, true)
	time.Sleep(100 * time.Millisecond)
	r.event(1, arrow, false)
	n := len(got())
	time.Sleep(50 * time.Millisecond)
	s := got()
	if len(s) != n {
		t.Fatalf("释放后还在连发：%d -> %d", n, len(s))
	}
	if len(s) < 4 || !s[0].down || s[0].isRepeat || s[len(s)-1].down {
		t.Fatalf("事件序列不对：%v", s)
	}
	for _, e := range s[1 : len(s)-1] {
		if !e.down || !e.isRepeat {
			t.Fatalf("中间应全是连发按下：%v", s)
		}
	}
}

func TestNoRepeat(t *testing.T) {
	for _, a := range []macAction{
		{key: 38, flags: flagCommand, nx: -1}, // ⌘J
		{key: -1, nx: 16},                     // 播放
	} {
		r, got := newTestRepeater()
		r.event(1, a, true)
		time.Sleep(80 * time.Millisecond)
		r.event(1, a, false)
		if s := got(); len(s) != 2 {
			t.Fatalf("%+v 不应连发：%v", a, s)
		}
	}
	if !(macAction{key: -1, nx: 0}).repeats() {
		t.Fatal("音量 + 应连发")
	}
}

func TestRepeatTwoKeys(t *testing.T) {
	r, got := newTestRepeater()
	r.event(1, macAction{key: 126, nx: -1}, true)
	r.event(2, macAction{key: 125, nx: -1}, true)
	r.event(1, macAction{key: 126, nx: -1}, false)
	time.Sleep(80 * time.Millisecond)
	r.event(2, macAction{key: 125, nx: -1}, false)
	if len(got()) < 5 {
		t.Fatalf("第二个键应继续连发：%v", got())
	}
}
