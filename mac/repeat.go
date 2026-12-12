package main

// Auto-repeat for held single keys. The remote sends one press and one release,
// and macOS does not auto-repeat synthetic events, so we resend key-downs ourselves.

import (
	"sync"
	"time"
)

// repeats reports whether holding this action should auto-repeat:
// keys with Shift at most, as a real keyboard repeats, and volume up/down.
func (a macAction) repeats() bool {
	if a.hold != 0 {
		return false
	}
	if a.key >= 0 {
		return a.flags&^flagShift == 0
	}
	return a.nx == 0 || a.nx == 1
}

type repeater struct {
	post            func(a macAction, down, isRepeat bool)
	delay, interval func() time.Duration

	mu      sync.Mutex
	running map[byte]chan struct{} // closed to stop the repeat goroutine
	done    map[byte]chan struct{} // closed when that goroutine has exited
}

func newRepeater(post func(a macAction, down, isRepeat bool), delay, interval func() time.Duration) *repeater {
	return &repeater{post: post, delay: delay, interval: interval,
		running: map[byte]chan struct{}{}, done: map[byte]chan struct{}{}}
}

// event sends the press or release and starts or stops repeating for button u.
func (r *repeater) event(u byte, a macAction, down bool) {
	r.stop(u) // a release ends the repeat before the key-up goes out
	r.post(a, down, false)
	if !down || !a.repeats() {
		return
	}
	stop, done := make(chan struct{}), make(chan struct{})
	r.mu.Lock()
	r.running[u], r.done[u] = stop, done
	r.mu.Unlock()
	go func() {
		defer close(done)
		t := time.NewTimer(r.delay())
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				r.post(a, true, true)
				t.Reset(r.interval())
			}
		}
	}()
}

func (r *repeater) stop(u byte) {
	r.mu.Lock()
	stop, done := r.running[u], r.done[u]
	delete(r.running, u)
	delete(r.done, u)
	r.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
}
