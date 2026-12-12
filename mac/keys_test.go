package main

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestTypeTextChunks(t *testing.T) {
	original := postTextChunk
	defer func() { postTextChunk = original }()
	for _, tc := range []struct {
		text  string
		sizes []int
	}{
		{strings.Repeat("a", 45), []int{20, 20, 5}},
		{strings.Repeat("音", 19) + "😀好", []int{19, 3}},
		{"", nil},
	} {
		var sizes []int
		var typed strings.Builder
		postTextChunk = func(chunk []uint16) {
			sizes = append(sizes, len(chunk))
			typed.WriteString(string(utf16.Decode(chunk)))
		}
		typeText(tc.text)
		if !slices.Equal(sizes, tc.sizes) || typed.String() != tc.text {
			t.Errorf("chunk sizes %v, text %q", sizes, typed.String())
		}
	}
}

func TestLiveTyping(t *testing.T) {
	var events []string
	typing := liveTyping{
		backspace: func() { events = append(events, "backspace") },
		insert:    func(s string) { events = append(events, s) },
	}
	for i, tc := range []struct {
		text string
		want []string
	}{
		{"你好", []string{"你好"}},
		{"你好吗", []string{"吗"}},
		{"你号码", []string{"backspace", "backspace", "号码"}},
		{"你号码", nil},
		{"你号码😀", []string{"😀"}},
		{"你号码", []string{"backspace"}},
	} {
		events = nil
		typing.update(tc.text)
		if !slices.Equal(events, tc.want) {
			t.Errorf("update %d: events = %q, want %q", i, events, tc.want)
		}
	}
}
