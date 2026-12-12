package main

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func TestLogLevels(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if loadLogLevel() != levelQuiet {
		t.Fatal("default should be quiet")
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(nil)
	defer setLogLevel(levelQuiet)

	setLogLevel(levelQuiet)
	logInfo("i1")
	logDebug("d1")
	setLogLevel(levelInfo)
	logInfo("i2")
	logDebug("d2")
	setLogLevel(levelDebug)
	logDebug("d3")
	got := buf.String()
	for _, want := range []string{"i2", "d3"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %q", want, got)
		}
	}
	for _, no := range []string{"i1", "d1", "d2"} {
		if strings.Contains(got, no) {
			t.Errorf("%s logged at the wrong level: %q", no, got)
		}
	}

	if err := saveLogLevel(levelDebug); err != nil {
		t.Fatal(err)
	}
	if loadLogLevel() != levelDebug {
		t.Fatal("saved level not read back")
	}
}

// postMediaKey used to see NSEvent as nil: the class was looked up before AppKit loaded.
func TestMediaKeyEvent(t *testing.T) {
	if err := loadKeys(); err != nil {
		t.Fatal(err)
	}
	if mediaKeyEvent(0, true) == 0 {
		t.Fatal("no NSEvent for volume up")
	}
}
