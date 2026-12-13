package main

// mSBC decoding through Homebrew's libavcodec, and playback into an output
// device (BlackHole) through an AudioQueue. Both are called with purego, no cgo.

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	frameBytes   = 57
	frameSamples = 120 // one mSBC frame: 7.5 ms at 16 kHz
	sampleRate   = 16000
	ffmpegLib    = "/opt/homebrew/opt/ffmpeg/lib/"
)

// Struct offsets in FFmpeg 8 (libavcodec 63, libavutil 61), measured with offsetof.
// newDecoder refuses other major versions instead of reading the wrong fields.
const (
	codecIDSBC       = 86103
	pktDataOff       = 24
	pktSizeOff       = 32
	frameNbSamples   = 112
	frameFormatOff   = 116
	ctxSampleRateOff = 344
	ctxChLayoutOff   = 352
	sampleFmtS16     = 1
	sampleFmtS16P    = 6
	avInputPadding   = 64
	wantAvcodecMajor = 63
	wantAvutilMajor  = 61
)

var (
	avcodecVersion       func() uint32
	avutilVersion        func() uint32
	avcodecFindDecoder   func(id int32) uintptr
	avcodecAllocContext3 func(codec uintptr) uintptr
	avcodecOpen2         func(ctx, codec, opts uintptr) int32
	avcodecSendPacket    func(ctx, pkt uintptr) int32
	avcodecReceiveFrame  func(ctx, frame uintptr) int32
	avcodecFlushBuffers  func(ctx uintptr)
	avPacketAlloc        func() uintptr
	avFrameAlloc         func() uintptr
	avMalloc             func(size uintptr) uintptr
	avChannelLayoutDef   func(layout uintptr, channels int32)
	avLogSetLevel        func(level int32)
)

func dlopen(path string) (uintptr, error) {
	return purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
}

func loadFFmpeg() error {
	avutil, err := dlopen(ffmpegLib + "libavutil.dylib")
	if err != nil {
		return fmt.Errorf("加载 libavutil 失败（brew install ffmpeg）：%w", err)
	}
	avcodec, err := dlopen(ffmpegLib + "libavcodec.dylib")
	if err != nil {
		return fmt.Errorf("加载 libavcodec 失败：%w", err)
	}
	purego.RegisterLibFunc(&avcodecVersion, avcodec, "avcodec_version")
	purego.RegisterLibFunc(&avutilVersion, avutil, "avutil_version")
	purego.RegisterLibFunc(&avcodecFindDecoder, avcodec, "avcodec_find_decoder")
	purego.RegisterLibFunc(&avcodecAllocContext3, avcodec, "avcodec_alloc_context3")
	purego.RegisterLibFunc(&avcodecOpen2, avcodec, "avcodec_open2")
	purego.RegisterLibFunc(&avcodecSendPacket, avcodec, "avcodec_send_packet")
	purego.RegisterLibFunc(&avcodecReceiveFrame, avcodec, "avcodec_receive_frame")
	purego.RegisterLibFunc(&avcodecFlushBuffers, avcodec, "avcodec_flush_buffers")
	purego.RegisterLibFunc(&avPacketAlloc, avcodec, "av_packet_alloc")
	purego.RegisterLibFunc(&avFrameAlloc, avutil, "av_frame_alloc")
	purego.RegisterLibFunc(&avMalloc, avutil, "av_malloc")
	purego.RegisterLibFunc(&avChannelLayoutDef, avutil, "av_channel_layout_default")
	purego.RegisterLibFunc(&avLogSetLevel, avutil, "av_log_set_level")
	return nil
}

type decoder struct{ ctx, pkt, frame, buf uintptr }

func at[T any](base, off uintptr) *T { return (*T)(unsafe.Add(unsafe.Pointer(base), off)) }

func newDecoder() (*decoder, error) {
	if major := avcodecVersion() >> 16; major != wantAvcodecMajor {
		return nil, fmt.Errorf("libavcodec 主版本 %d，本程序按 %d 编写，需要重新核对结构体偏移", major, wantAvcodecMajor)
	}
	if major := avutilVersion() >> 16; major != wantAvutilMajor {
		return nil, fmt.Errorf("libavutil 主版本 %d，本程序按 %d 编写，需要重新核对结构体偏移", major, wantAvutilMajor)
	}
	avLogSetLevel(16) // AV_LOG_ERROR
	codec := avcodecFindDecoder(codecIDSBC)
	if codec == 0 {
		return nil, fmt.Errorf("FFmpeg 没有 SBC 解码器")
	}
	d := &decoder{ctx: avcodecAllocContext3(codec), pkt: avPacketAlloc(), frame: avFrameAlloc(),
		buf: avMalloc(frameBytes + avInputPadding)}
	if d.ctx == 0 || d.pkt == 0 || d.frame == 0 || d.buf == 0 {
		return nil, fmt.Errorf("FFmpeg 分配内存失败")
	}
	// The SBC decoder reads the layout from the context; mSBC is always 16 kHz mono.
	*at[int32](d.ctx, ctxSampleRateOff) = sampleRate
	avChannelLayoutDef(d.ctx+ctxChLayoutOff, 1)
	if r := avcodecOpen2(d.ctx, codec, 0); r < 0 {
		return nil, fmt.Errorf("avcodec_open2 = %d", r)
	}
	return d, nil
}

func (d *decoder) reset() { avcodecFlushBuffers(d.ctx) }

// decode appends the samples of one 57-byte mSBC frame to out. The packet points
// at C memory (av_malloc), so FFmpeg never holds a Go pointer.
func (d *decoder) decode(frame []byte, out []int16) ([]int16, error) {
	buf := unsafe.Slice((*byte)(unsafe.Pointer(d.buf)), frameBytes+avInputPadding)
	clear(buf)
	copy(buf, frame)
	*at[uintptr](d.pkt, pktDataOff) = d.buf
	*at[int32](d.pkt, pktSizeOff) = int32(len(frame))
	if r := avcodecSendPacket(d.ctx, d.pkt); r < 0 {
		return out, fmt.Errorf("send_packet = %d", r)
	}
	for avcodecReceiveFrame(d.ctx, d.frame) == 0 {
		n := int(*at[int32](d.frame, frameNbSamples))
		if n == 0 {
			continue
		}
		if f := *at[int32](d.frame, frameFormatOff); f != sampleFmtS16 && f != sampleFmtS16P {
			return out, fmt.Errorf("采样格式 %d", f)
		}
		data := *at[uintptr](d.frame, 0) // data[0]
		out = append(out, unsafe.Slice((*int16)(unsafe.Pointer(data)), n)...)
	}
	return out, nil
}

// ---------- AudioQueue output ----------

func fourCC(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

type propAddr struct{ selector, scope, element uint32 }

type asbd struct {
	sampleRate                                   float64
	formatID, formatFlags                        uint32
	bytesPerPacket, framesPerPacket, bytesPerFrm uint32
	channels, bitsPerChannel, reserved           uint32
}

type aqBuffer struct { // AudioQueueBuffer, leading fields
	capacity uint32
	_        uint32
	data     uintptr
	size     uint32
}

var (
	audioObjectGetPropertyDataSize func(obj uint32, addr *propAddr, qsz uint32, q uintptr, size *uint32) int32
	audioObjectGetPropertyData     func(obj uint32, addr *propAddr, qsz uint32, q uintptr, size *uint32, out unsafe.Pointer) int32
	cfStringGetCString             func(s uintptr, buf *byte, size int, enc uint32) bool
	cfRelease                      func(uintptr)
	audioQueueNewOutput            func(f *asbd, cb, user, runLoop, mode uintptr, flags uint32, q *uintptr) int32
	audioQueueSetProperty          func(q uintptr, id uint32, data unsafe.Pointer, size uint32) int32
	audioQueueAllocateBuffer       func(q uintptr, size uint32, buf *uintptr) int32
	audioQueueEnqueueBuffer        func(q, buf uintptr, n uint32, desc uintptr) int32
	audioQueueStart                func(q, t uintptr) int32
	audioQueueDispose              func(q uintptr, immediate bool) int32
)

func loadAudio() error {
	ca, err := dlopen("/System/Library/Frameworks/CoreAudio.framework/CoreAudio")
	if err != nil {
		return err
	}
	tb, err := dlopen("/System/Library/Frameworks/AudioToolbox.framework/AudioToolbox")
	if err != nil {
		return err
	}
	cf, err := dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	if err != nil {
		return err
	}
	purego.RegisterLibFunc(&audioObjectGetPropertyDataSize, ca, "AudioObjectGetPropertyDataSize")
	purego.RegisterLibFunc(&audioObjectGetPropertyData, ca, "AudioObjectGetPropertyData")
	purego.RegisterLibFunc(&cfStringGetCString, cf, "CFStringGetCString")
	purego.RegisterLibFunc(&cfRelease, cf, "CFRelease")
	purego.RegisterLibFunc(&audioQueueNewOutput, tb, "AudioQueueNewOutput")
	purego.RegisterLibFunc(&audioQueueSetProperty, tb, "AudioQueueSetProperty")
	purego.RegisterLibFunc(&audioQueueAllocateBuffer, tb, "AudioQueueAllocateBuffer")
	purego.RegisterLibFunc(&audioQueueEnqueueBuffer, tb, "AudioQueueEnqueueBuffer")
	purego.RegisterLibFunc(&audioQueueStart, tb, "AudioQueueStart")
	purego.RegisterLibFunc(&audioQueueDispose, tb, "AudioQueueDispose")
	return nil
}

func cfString(s uintptr) string {
	var b [256]byte
	if s == 0 || !cfStringGetCString(s, &b[0], len(b), 0x08000100) { // UTF-8
		return ""
	}
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b[:])
}

// findOutput returns the UID (a retained CFString) of the first output device whose name contains want.
func findOutput(want string) (uid uintptr, name string, err error) {
	devs := propAddr{fourCC("dev#"), fourCC("glob"), 0}
	var size uint32
	if e := audioObjectGetPropertyDataSize(1, &devs, 0, 0, &size); e != 0 || size == 0 {
		return 0, "", fmt.Errorf("读取音频设备列表失败 %d", e)
	}
	ids := make([]uint32, size/4)
	audioObjectGetPropertyData(1, &devs, 0, 0, &size, unsafe.Pointer(&ids[0]))
	for _, id := range ids {
		var ssz uint32
		audioObjectGetPropertyDataSize(id, &propAddr{fourCC("stm#"), fourCC("outp"), 0}, 0, 0, &ssz)
		if ssz == 0 {
			continue
		}
		var nameRef, uidRef uintptr
		sz := uint32(8)
		audioObjectGetPropertyData(id, &propAddr{fourCC("lnam"), fourCC("glob"), 0}, 0, 0, &sz, unsafe.Pointer(&nameRef))
		n := cfString(nameRef)
		if nameRef != 0 {
			cfRelease(nameRef)
		}
		if !strings.Contains(n, want) {
			continue
		}
		sz = 8
		audioObjectGetPropertyData(id, &propAddr{fourCC("uid "), fourCC("glob"), 0}, 0, 0, &sz, unsafe.Pointer(&uidRef))
		if uidRef != 0 {
			return uidRef, n, nil
		}
	}
	return 0, "", fmt.Errorf("找不到名称包含 %q 的输出设备", want)
}

// jitter is the buffer between the network goroutine and the audio callback.
type jitter struct {
	mu      sync.Mutex
	s       []int16
	playing bool
}

func (j *jitter) push(s []int16) {
	j.mu.Lock()
	j.s = append(j.s, s...)
	if len(j.s) > 2400 { // the remote's clock and BlackHole's drift; keep latency under 150 ms
		j.s = append(j.s[:0], j.s[len(j.s)-960:]...)
	}
	j.mu.Unlock()
}

func (j *jitter) flush() {
	j.mu.Lock()
	j.s = j.s[:0]
	j.playing = false
	j.mu.Unlock()
}

func (j *jitter) fill(out []int16) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.playing && len(j.s) >= 3*frameSamples { // 22.5 ms of prebuffer
		j.playing = true
	}
	n := 0
	if j.playing {
		n = copy(out, j.s)
		j.s = append(j.s[:0], j.s[n:]...)
		if n < len(out) {
			j.playing = false
		}
	}
	clear(out[n:])
}

// startOutput plays j into the named device, 20 ms per buffer, for as long as the process runs.
func startOutput(device string, j *jitter) (name string, err error) {
	uid, name, err := findOutput(device)
	if err != nil {
		return "", err
	}
	defer cfRelease(uid)
	format := asbd{sampleRate: sampleRate, formatID: fourCC("lpcm"), formatFlags: 4 | 8, // signed int, packed
		bytesPerPacket: 2, framesPerPacket: 1, bytesPerFrm: 2, channels: 1, bitsPerChannel: 16}
	cb := purego.NewCallback(func(user, queue, buf uintptr) uintptr {
		b := (*aqBuffer)(unsafe.Pointer(buf))
		j.fill(unsafe.Slice((*int16)(unsafe.Pointer(b.data)), b.capacity/2))
		b.size = b.capacity
		audioQueueEnqueueBuffer(queue, buf, 0, 0)
		return 0
	})
	var q uintptr
	if e := audioQueueNewOutput(&format, cb, 0, 0, 0, 0, &q); e != 0 {
		return "", fmt.Errorf("AudioQueueNewOutput = %d", e)
	}
	defer func() {
		if err != nil {
			audioQueueDispose(q, true)
		}
	}()
	if e := audioQueueSetProperty(q, fourCC("aqcd"), unsafe.Pointer(&uid), 8); e != 0 {
		return "", fmt.Errorf("设置输出设备失败 %d", e)
	}
	for i := 0; i < 3; i++ {
		var b uintptr
		if e := audioQueueAllocateBuffer(q, 640, &b); e != 0 {
			return "", fmt.Errorf("AudioQueueAllocateBuffer = %d", e)
		}
		ab := (*aqBuffer)(unsafe.Pointer(b))
		clear(unsafe.Slice((*byte)(unsafe.Pointer(ab.data)), ab.capacity))
		ab.size = ab.capacity
		if e := audioQueueEnqueueBuffer(q, b, 0, 0); e != 0 {
			return "", fmt.Errorf("AudioQueueEnqueueBuffer = %d", e)
		}
	}
	if e := audioQueueStart(q, 0); e != 0 {
		return "", fmt.Errorf("AudioQueueStart = %d", e)
	}
	return name, nil
}
