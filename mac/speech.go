package main

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var (
	poolPush func() uintptr
	poolPop  func(uintptr)

	selAlloc        = objc.RegisterName("alloc")
	selRelease      = objc.RegisterName("release")
	selInitBuffer   = objc.RegisterName("initWithPCMFormat:frameCapacity:")
	selFrameLength  = objc.RegisterName("setFrameLength:")
	selFloatData    = objc.RegisterName("floatChannelData")
	selAppendBuffer = objc.RegisterName("appendAudioPCMBuffer:")
)

var loadSpeech = sync.OnceValue(func() error {
	purego.RegisterLibFunc(&poolPush, purego.RTLD_DEFAULT, "objc_autoreleasePoolPush")
	purego.RegisterLibFunc(&poolPop, purego.RTLD_DEFAULT, "objc_autoreleasePoolPop")
	for _, path := range []string{
		"/System/Library/Frameworks/Speech.framework/Speech",
		"/System/Library/Frameworks/AVFAudio.framework/AVFAudio",
	} {
		if _, err := dlopen(path); err != nil {
			return err
		}
	}
	return nil
})

// The connection goroutine owns these channels. Each press gets a separate
// audio stream, but disconnect cancels even tasks still waiting for a final.
type macSpeech struct {
	current *speechUtterance
	update  func(func(*status))
	typing  wakeTyping
	stop    chan struct{}
	done    chan struct{}
	audio   chan [frameSamples]int16
}

func (m *macSpeech) start() {
	if m.stop == nil {
		m.stop = make(chan struct{})
	}
	previous := m.done
	u := &speechUtterance{
		audio:  make(chan [frameSamples]int16, 32),
		stop:   m.stop,
		done:   make(chan struct{}),
		typing: m.typing,
	}
	m.current, m.audio, m.done = u, u.audio, u.done
	m.update(func(st *status) { st.macRecognizing++ })
	go func() {
		defer close(u.done)
		summary := u.run(previous)
		m.update(func(st *status) {
			st.macRecognizing--
			if summary != "" {
				st.lastVoice = summary
			}
		})
	}()
}

func (m *macSpeech) toMic() bool {
	return m.current != nil && m.current.toMic.Load()
}

func (m *macSpeech) add(pcm []int16) {
	// The decoder reuses its output slice.
	select {
	case m.audio <- [frameSamples]int16(pcm):
	case <-m.done:
	}
}

func (m *macSpeech) end() {
	close(m.audio)
}

func (m *macSpeech) cancel() {
	if m.stop != nil {
		close(m.stop)
		<-m.done
		m.current, m.stop, m.done, m.audio = nil, nil, nil, nil
	}
}

type speechUtterance struct {
	toMic   atomic.Bool
	audio   chan [frameSamples]int16
	stop    <-chan struct{}
	done    chan struct{}
	typing  wakeTyping
	pending []int16
}

// Keep receiving frames while the first permission prompt is open or the
// preceding utterance is finishing. Neither should block the phone connection.
func (u *speechUtterance) wait(ready <-chan struct{}) bool {
	for {
		select {
		case <-u.stop:
			return false
		case <-ready:
			return true
		case frame, ok := <-u.audio:
			if !ok {
				u.audio = nil
				continue
			}
			u.pending = append(u.pending, frame[:]...)
		}
	}
}

const (
	speechUnavailable   = "识别失败（系统语音识别不可用）"
	speechDenied        = "识别失败（未获得语音识别权限）"
	speechNotDetermined = 0
	speechAuthorized    = 3
)

func (u *speechUtterance) run(previous <-chan struct{}) string {
	if previous != nil && !u.wait(previous) {
		<-previous // cancel waits for the whole chain of presses
		return ""
	}
	select {
	case <-u.stop:
		return ""
	default:
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if loadSpeech() != nil {
		return speechUnavailable
	}
	defer poolPop(poolPush())

	class := objc.ID(objc.GetClass("SFSpeechRecognizer"))
	if class == 0 {
		return speechUnavailable
	}
	auth := objc.Send[int](class, objc.RegisterName("authorizationStatus"))
	if auth == speechNotDetermined {
		// A bare Go executable has no usage description. macOS would
		// terminate it if we tried to display the permission prompt.
		bundle := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
		key := objc.ID(objc.GetClass("NSString")).Send(selStringWithUTF8, "NSSpeechRecognitionUsageDescription")
		if bundle.Send(objc.RegisterName("objectForInfoDictionaryKey:"), key) == 0 {
			return speechUnavailable
		}
		ready := make(chan struct{})
		block := objc.NewBlock(func(_ objc.Block, status int) {
			auth = status
			close(ready)
		})
		class.Send(objc.RegisterName("requestAuthorization:"), block)
		block.Release()
		if !u.wait(ready) {
			return ""
		}
	}
	if auth != speechAuthorized {
		return speechDenied
	}

	identifier := objc.ID(objc.GetClass("NSString")).Send(selStringWithUTF8, "zh-CN")
	locale := objc.ID(objc.GetClass("NSLocale")).Send(objc.RegisterName("localeWithLocaleIdentifier:"), identifier)
	recognizer := class.Send(selAlloc).Send(objc.RegisterName("initWithLocale:"), locale)
	defer recognizer.Send(selRelease)
	if recognizer == 0 || !objc.Send[bool](recognizer, objc.RegisterName("isAvailable")) {
		return speechUnavailable
	}

	format := objc.ID(objc.GetClass("AVAudioFormat")).Send(selAlloc).Send(
		objc.RegisterName("initStandardFormatWithSampleRate:channels:"), float64(sampleRate), uint32(1))
	defer format.Send(selRelease)
	request := objc.ID(objc.GetClass("SFSpeechAudioBufferRecognitionRequest")).Send(objc.RegisterName("new"))
	defer request.Send(selRelease)
	if format == 0 || request == 0 {
		return speechUnavailable
	}
	request.Send(objc.RegisterName("setShouldReportPartialResults:"), true)

	results := make(chan speechResult, 16)
	handler := speechHandler(results, u.done)
	task := recognizer.Send(objc.RegisterName("recognitionTaskWithRequest:resultHandler:"), request, handler)
	handler.Release()
	if task == 0 {
		return speechUnavailable
	}
	task.Send(objc.RegisterName("retain"))
	defer task.Send(selRelease)
	summary, finished := u.stream(request, format, results)
	if !finished {
		task.Send(objc.RegisterName("cancel"))
	}
	return summary
}

type speechResult struct {
	text    string
	final   bool
	failure string
}

func speechHandler(results chan<- speechResult, done <-chan struct{}) objc.Block {
	return objc.NewBlock(func(_ objc.Block, result, err objc.ID) {
		var r speechResult
		if err != 0 {
			// Only expose the numeric NSError code, never the transcript.
			r.failure = fmt.Sprintf("识别失败（系统错误 %d）", objc.Send[int](err, objc.RegisterName("code")))
		} else if result != 0 {
			best := result.Send(objc.RegisterName("bestTranscription"))
			text := best.Send(objc.RegisterName("formattedString"))
			r.text = objc.Send[string](text, objc.RegisterName("UTF8String"))
			r.final = objc.Send[bool](result, objc.RegisterName("isFinal"))
		} else {
			return
		}
		select {
		case results <- r:
		case <-done:
		}
	})
}

// Only a final result or an NSError finishes the native task. On other
// exits the caller must cancel it before releasing the request.
func (u *speechUtterance) stream(request, format objc.ID, results <-chan speechResult) (summary string, finished bool) {
	u.typing.stop = u.stop
	u.typing.onWake = func() { u.toMic.Store(true) }
	if len(u.pending) > 0 {
		if !appendPCM(request, format, u.pending) {
			return speechUnavailable, false
		}
		u.pending = nil
	}
	if u.audio == nil {
		request.Send(objc.RegisterName("endAudio"))
	}
	for {
		select {
		case <-u.stop:
			return "", false
		case frame, ok := <-u.audio:
			if !ok {
				u.audio = nil
				request.Send(objc.RegisterName("endAudio"))
				continue
			}
			if !u.toMic.Load() && !appendPCM(request, format, frame[:]) {
				return speechUnavailable, false
			}
		case r := <-results:
			select {
			case <-u.stop:
				return "", false
			default:
			}
			if r.failure != "" {
				if u.toMic.Load() {
					return summary, true
				}
				return r.failure, true
			}
			summary = u.typing.update(r.text, r.final)
			if r.final {
				return summary, true
			}
		}
	}
}

func appendPCM(request, format objc.ID, pcm []int16) bool {
	defer poolPop(poolPush())
	n := uint32(len(pcm))
	buffer := objc.ID(objc.GetClass("AVAudioPCMBuffer")).Send(selAlloc).Send(selInitBuffer, format, n)
	defer buffer.Send(selRelease)
	if buffer == 0 {
		return false
	}
	buffer.Send(selFrameLength, n)
	channels := objc.Send[**float32](buffer, selFloatData)
	if channels == nil || *channels == nil {
		return false
	}
	mono := unsafe.Slice(*channels, len(pcm))
	for i, sample := range pcm {
		mono[i] = float32(sample) / 32768
	}
	request.Send(selAppendBuffer, buffer)
	return true
}
