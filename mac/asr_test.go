package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWAVBytes(t *testing.T) {
	// RIFF size 42, PCM fmt size 16, mono, 16000 Hz, 32000 B/s, 2 B/sample, 16 bits.
	want, err := hex.DecodeString("524946462a00000057415645666d7420" +
		"1000000001000100803e0000007d0000020010006461746106000000" +
		"00803412ffff")
	if err != nil {
		t.Fatal(err)
	}
	if got := wavBytes([]int16{-32768, 0x1234, -1}, 16000); !bytes.Equal(got, want) {
		t.Fatalf("WAV = %x, want %x", got, want)
	}
}

func TestASRRequest(t *testing.T) {
	pcm := []int16{100, -100}
	var requests atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/tools/asr" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("incorrect method, path or authorization")
		}
		form, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		part, err := form.NextPart()
		if err != nil {
			t.Error(err)
			return
		}
		if part.FormName() != "file" || part.FileName() != "speech.wav" || part.Header.Get("Content-Type") != "audio/wav" {
			t.Errorf("incorrect file part: %v", part.Header)
		}
		got, err := io.ReadAll(part)
		if err != nil || !bytes.Equal(got, wavBytes(pcm, sampleRate)) {
			t.Error("incorrect WAV payload", err)
		}
		if _, err := form.NextPart(); err != io.EOF {
			t.Error("expected only the file part", err)
		}
		fmt.Fprint(w, `{"request_id":"test","text":"你好","duration_ms":300}`)
	}))
	defer endpoint.Close()
	client := &asrClient{baseURL: endpoint.URL}
	if _, err := client.recognize(pcm); err == nil || err.Error() != "未设置 DeepSeek 密钥" || requests.Load() != 0 {
		t.Fatalf("empty key: requests=%d, err=%v", requests.Load(), err)
	}
	client.setKey("test-key")
	if got, err := client.recognize(pcm); err != nil || got != "你好" || requests.Load() != 1 {
		t.Fatalf("recognize: requests=%d, text=%q, err=%v", requests.Load(), got, err)
	}
}

func TestASRErrors(t *testing.T) {
	for code, want := range map[int]string{
		400: "400 格式错误", 401: "401 密钥无效", 403: "403 密钥无效", 413: "413 文件太大",
		429: "429 并发超限", 503: "503 服务繁忙", 504: "504 识别超时", 500: "500",
	} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "private response detail", code)
			}))
			defer endpoint.Close()
			c := &asrClient{baseURL: endpoint.URL, key: "test-key"}
			if _, err := c.recognize(nil); err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

func TestASRWorker(t *testing.T) {
	const key = "test-private-key"
	var requests atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 2 {
			http.Error(w, "private service detail", 503)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		b, err := io.ReadAll(file)
		if err != nil || len(b) != 46 {
			t.Error("expected a single sample", err)
			return
		}
		if b[44] == 3 {
			fmt.Fprint(w, `{"text":"嘿Siri，私密3"}`)
			return
		}
		fmt.Fprintf(w, `{"text":"私密%d"}`, b[44])
	}))
	defer endpoint.Close()

	var logs bytes.Buffer
	oldLevel := curLevel.Load()
	oldOutput := log.Writer()
	log.SetOutput(&logs)
	setLogLevel(levelDebug)
	defer func() { log.SetOutput(oldOutput); setLogLevel(int(oldLevel)) }()

	jobs := make(chan []int16, 3)
	for _, sample := range []int16{1, 2, 3} {
		jobs <- []int16{sample}
	}
	close(jobs)
	var typed, states []string
	srv := server{notify: func(st status) {
		if st.recognizing {
			states = append(states, "正在识别…")
		} else {
			states = append(states, st.lastVoice)
		}
	}}
	oldLaunch, oldReturn := launchSiri, postReturn
	defer func() { launchSiri, postReturn = oldLaunch, oldReturn }()
	launchSiri = func() bool {
		typed = append(typed, "launch")
		return true
	}
	postReturn = func() { typed = append(typed, "return") }
	typing := wakeTyping{typing: liveTyping{
		insert: func(text string) { typed = append(typed, text) },
	}}
	srv.runASR(&asrClient{baseURL: endpoint.URL, key: key}, jobs, typing.typeResult)
	if !slices.Equal(typed, []string{"私密1", "launch", "私密3", "return"}) {
		t.Fatalf("typed out of order or after error: %q", typed)
	}
	if !slices.Equal(states, []string{"正在识别…", "识别 3 字", "正在识别…", "识别失败（503 服务繁忙）", "正在识别…", "交给 Siri（3 字）"}) {
		t.Fatalf("worker status: %q", states)
	}
	for _, private := range []string{key, "私密", "RIFF", "private service detail"} {
		if strings.Contains(logs.String(), private) {
			t.Error("private data appeared in debug logs")
		}
	}
}
