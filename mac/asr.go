package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

func deepSeekKeyPath() string {
	return filepath.Join(filepath.Dir(keymapPath()), "deepseek_key")
}

func loadDeepSeekKey() (string, error) {
	b, err := os.ReadFile(deepSeekKeyPath())
	if os.IsNotExist(err) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

func saveDeepSeekKey(key string) error {
	path := deepSeekKeyPath()
	key = strings.TrimSpace(key)
	if key == "" {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return saveConfig(path, []byte(key+"\n"))
}

func wavBytes(pcm []int16, rate int) []byte {
	b := make([]byte, 44+2*len(pcm))
	le := binary.LittleEndian
	copy(b, "RIFF")
	le.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	le.PutUint32(b[16:], 16)
	le.PutUint16(b[20:], 1) // PCM
	le.PutUint16(b[22:], 1) // mono
	le.PutUint32(b[24:], uint32(rate))
	le.PutUint32(b[28:], uint32(2*rate))
	le.PutUint16(b[32:], 2)
	le.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	le.PutUint32(b[40:], uint32(2*len(pcm)))
	for i, sample := range pcm {
		le.PutUint16(b[44+2*i:], uint16(sample))
	}
	return b
}

type asrClient struct {
	baseURL string
	mu      sync.Mutex
	key     string
}

func (c *asrClient) apiKey() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.key
}

func (c *asrClient) setKey(key string) {
	c.mu.Lock()
	c.key = key
	c.mu.Unlock()
}

var asrHTTP = &http.Client{
	Timeout: 60 * time.Second,
	// Never forward the recording to a redirect target.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c *asrClient) recognize(pcm []int16) (string, error) {
	key := c.apiKey()
	if key == "" {
		return "", errors.New("未设置 DeepSeek 密钥")
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="speech.wav"`},
		"Content-Type":        {"audio/wav"},
	})
	if err != nil {
		return "", errors.New("创建音频文件失败")
	}
	if _, err := file.Write(wavBytes(pcm, sampleRate)); err != nil {
		return "", errors.New("写入音频失败")
	}
	if err := form.Close(); err != nil {
		return "", errors.New("生成请求失败")
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/v1/tools/asr", &body)
	if err != nil {
		return "", errors.New("识别地址无效")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := asrHTTP.Do(req)
	if err != nil {
		if os.IsTimeout(err) {
			return "", errors.New("识别超时")
		}
		return "", errors.New("网络错误")
	}
	defer resp.Body.Close()
	// Only expose local messages: server errors may contain sensitive data.
	if resp.StatusCode != http.StatusOK {
		reason := map[int]string{
			400: "格式错误", 401: "密钥无效", 403: "密钥无效", 413: "文件太大",
			429: "并发超限", 503: "服务繁忙", 504: "识别超时",
		}[resp.StatusCode]
		if reason == "" {
			return "", fmt.Errorf("%d", resp.StatusCode)
		}
		return "", fmt.Errorf("%d %s", resp.StatusCode, reason)
	}
	var result struct {
		Text *string `json:"text"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || result.Text == nil {
		return "", errors.New("识别结果格式错误")
	}
	return *result.Text, nil
}

// A single worker keeps recognition and typing in the order of key releases.
func (s *server) runASR(client *asrClient, speech <-chan []int16, typeResult func(string) string) {
	for pcm := range speech {
		s.update(func(st *status) { st.recognizing = true })
		text, err := client.recognize(pcm)
		var summary string
		if err != nil {
			log.Println("语音识别失败：", err)
			summary = "识别失败（" + err.Error() + "）"
		} else {
			summary = typeResult(text)
			n := utf8.RuneCountInString(text)
			logInfo("识别完成 %.1f 秒，%d 字", float64(len(pcm))/sampleRate, n)
		}
		s.update(func(st *status) {
			st.recognizing = false
			st.lastVoice = summary
		})
	}
}
