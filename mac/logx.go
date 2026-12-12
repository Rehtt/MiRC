package main

// Log levels. Quiet (the default) keeps only errors; info adds connections,
// voice summaries and saves; debug adds every key press.
// The level is kept in ~/.config/mirc/loglevel and set from the tray menu.

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const (
	levelQuiet = iota
	levelInfo
	levelDebug
)

var logLevels = []struct{ id, label string }{
	{"quiet", "安静（只记错误）"},
	{"info", "普通（连接、语音）"},
	{"debug", "详细（每个按键）"},
}

var curLevel atomic.Int32 // levelQuiet by default

func levelByID(id string) (int, bool) {
	for i, l := range logLevels {
		if l.id == id {
			return i, true
		}
	}
	return 0, false
}

func logLevelPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "mirc", "loglevel")
}

// loadLogLevel reads the saved level; a missing or unknown file means quiet.
func loadLogLevel() int {
	b, _ := os.ReadFile(logLevelPath())
	l, _ := levelByID(strings.TrimSpace(string(b)))
	return l
}

func setLogLevel(l int) { curLevel.Store(int32(l)) }

func saveLogLevel(l int) error {
	p := logLevelPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(logLevels[l].id+"\n"), 0o600)
}

func logInfo(format string, args ...any) {
	if curLevel.Load() >= levelInfo {
		log.Printf(format, args...)
	}
}

func logDebug(format string, args ...any) {
	if curLevel.Load() >= levelDebug {
		log.Printf(format, args...)
	}
}
