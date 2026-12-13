package main

import (
	"strings"
	"testing"
)

func TestNewRendererClampsWidth(t *testing.T) {
	tests := []struct {
		in   int
		want int
	}{
		{10, 78},
		{60, 60},
		{200, 118},
	}
	for _, tc := range tests {
		if got := newRenderer("plain", tc.in).Width; got != tc.want {
			t.Fatalf("newRenderer width %d = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestNewRendererStyle(t *testing.T) {
	if newRenderer("plain", 78).Color {
		t.Fatal("plain style enabled color")
	}
	if newRenderer("none", 78).Color {
		t.Fatal("none style enabled color")
	}
	if !newRenderer("color", 78).Color {
		t.Fatal("color style disabled color")
	}
}

func TestDisplayWidth(t *testing.T) {
	tests := map[string]int{
		"abc":     3,
		"日本語":     6,
		"Ａ":       2,
		"🙂":       2,
		"e\u0301": 1,
		"":        0,
	}
	for input, want := range tests {
		if got := displayWidth(input); got != want {
			t.Fatalf("displayWidth(%q) = %d, want %d", input, got, want)
		}
	}
}

func TestTruncateWidth(t *testing.T) {
	if got := truncateWidth("abc", 10); got != "abc" {
		t.Fatalf("short string changed: %q", got)
	}
	if got := truncateWidth("abc", 1); got != "" {
		t.Fatalf("max < 2 should return empty, got %q", got)
	}
	got := truncateWidth("日本語", 5)
	if displayWidth(got) > 5 {
		t.Fatalf("truncateWidth too wide: %q (%d)", got, displayWidth(got))
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("missing ellipsis: %q", got)
	}
}

func TestWrapText(t *testing.T) {
	if got := strings.Join(wrapText("one two three", 10), "|"); got != "one two|three" {
		t.Fatalf("got %q", got)
	}
}

func TestWrapTextLongWord(t *testing.T) {
	lines := wrapText(strings.Repeat("x", 25), 10)
	if strings.Join(lines, "") != strings.Repeat("x", 25) {
		t.Fatalf("long word was not preserved: %v", lines)
	}
	for _, line := range lines {
		if displayWidth(line) > 10 {
			t.Fatalf("line too wide (%d): %q", displayWidth(line), line)
		}
	}
}

func TestWrapTextWideRunes(t *testing.T) {
	for _, line := range wrapText(strings.Repeat("漢", 25), 10) {
		if displayWidth(line) > 10 {
			t.Fatalf("line too wide (%d): %q", displayWidth(line), line)
		}
	}
}

func TestWrapTextKeepsBlankLines(t *testing.T) {
	if got := strings.Join(wrapText("a\n\nb", 10), "|"); got != "a||b" {
		t.Fatalf("got %q", got)
	}
}

func TestIsHeaderLine(t *testing.T) {
	tests := map[string]bool{
		"[Class Bard | STR 12]": true,
		"  [note]  ":            true,
		"plain":                 false,
		"[unterminated":         false,
		"unterminated]":         false,
	}
	for input, want := range tests {
		if got := isHeaderLine(input); got != want {
			t.Fatalf("isHeaderLine(%q) = %v, want %v", input, got, want)
		}
	}
}
