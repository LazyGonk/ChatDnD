package main

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// ANSI palette: gold-on-blue, with a boxed frame.
const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiGold   = "\x1b[38;5;220m"
	ansiParch  = "\x1b[38;5;223m"
	ansiSilver = "\x1b[38;5;250m"
	ansiCyan   = "\x1b[38;5;51m"
	ansiRed    = "\x1b[38;5;203m"
	ansiBlue   = "\x1b[38;5;33m"
)

type Renderer struct {
	Color bool
	Width int
}

func newRenderer(style string, width int) *Renderer {
	if width < 40 {
		width = 78
	}
	if width > 118 {
		width = 118
	}
	r := &Renderer{Width: width}
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "plain", "none", "off":
		r.Color = false
	case "color":
		r.Color = true
	default:
		r.Color = isTerminal(os.Stdout)
	}
	if r.Color {
		enableVirtualTerminal()
	}
	return r
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func (r *Renderer) paint(code, s string) string {
	if !r.Color {
		return s
	}
	return code + s + ansiReset
}

// Banner is the title screen: boxed logo, gold lettering.
func (r *Renderer) Banner(model, configPath string) {
	if !r.Color {
		fmt.Printf("ChatDnD - %s  (config: %s)\n", model, configPath)
		fmt.Println("/help for commands, /exit to quit")
		fmt.Println()
		return
	}

	inner := 46
	center := func(s string, w int) string {
		n := utf8.RuneCountInString(s)
		if n >= w {
			return s
		}
		left := (w - n) / 2
		return strings.Repeat(" ", left) + s + strings.Repeat(" ", w-n-left)
	}

	fmt.Println()
	fmt.Println("   " + r.paint(ansiGold, "\u2726") + r.paint(ansiBlue, "  \u2500\u2500\u2500  ") + r.paint(ansiGold, "\u25c6") + r.paint(ansiBlue, "  \u2500\u2500\u2500  ") + r.paint(ansiGold, "\u2726"))
	fmt.Println("   " + r.paint(ansiSilver, "\u2554"+strings.Repeat("\u2550", inner)+"\u2557"))
	fmt.Println("   " + r.paint(ansiSilver, "\u2551") + r.paint(ansiGold+ansiBold, center("T H E   W A N D E R E R", inner)) + r.paint(ansiSilver, "\u2551"))
	fmt.Println("   " + r.paint(ansiSilver, "\u2551") + r.paint(ansiParch, center("C H A T D N D", inner)) + r.paint(ansiSilver, "\u2551"))
	fmt.Println("   " + r.paint(ansiSilver, "\u255a"+strings.Repeat("\u2550", inner)+"\u255d"))
	fmt.Println("   " + r.paint(ansiDim, center("roll or perish", inner)))
	fmt.Println()
	fmt.Println("   " + r.paint(ansiDim, fmt.Sprintf("%s  \u00b7  %s", model, configPath)))
	fmt.Println()
}

func (r *Renderer) Prompt() {
	if !r.Color {
		fmt.Print("you> ")
		return
	}
	fmt.Print(r.paint(ansiGold+ansiBold, "you> "))
}

// Reply renders tool activity, then the answer inside a titled window.
func (r *Renderer) Reply(text string, notes []string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}

	if !r.Color {
		for _, n := range notes {
			fmt.Printf("  [%s]\n", n)
		}
		fmt.Printf("\n%s\n\n", text)
		return
	}

	for _, n := range notes {
		fmt.Println("   " + r.paint(ansiDim+ansiCyan, "\u25b8 "+n))
	}

	lines := wrapText(text, r.Width-6)
	title := ""
	if len(lines) > 0 && isHeaderLine(lines[0]) {
		title = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(lines[0]), "["), "]")
		lines = lines[1:]
	}
	r.window(title, lines)
}

// Note prints a system line (errors, info) without a window.
func (r *Renderer) Note(text string) {
	if !r.Color {
		fmt.Println(text)
		return
	}
	fmt.Println("   " + r.paint(ansiDim, text))
}

func (r *Renderer) Error(text string) {
	if !r.Color {
		fmt.Printf("[error] %s\n", text)
		return
	}
	fmt.Println("   " + r.paint(ansiRed, "\u2717 "+text))
}

func (r *Renderer) window(title string, body []string) {
	inner := r.Width - 2

	// Chunky frame, capped on the right with diamonds.
	var top, bottom string
	if title == "" {
		top = "\u2554" + strings.Repeat("\u2550", inner) + "\u2557"
	} else {
		t := "[" + title + "]"
		if utf8.RuneCountInString(t) > inner-6 {
			t = truncateRunes(t, inner-6)
		}
		fill := inner - 1 - utf8.RuneCountInString(t)
		if fill < 0 {
			fill = 0
		}
		top = "\u2554\u2550" + t + strings.Repeat("\u2550", fill) + "\u2557"
	}
	bottom = "\u255a" + strings.Repeat("\u2550", inner) + "\u255d"

	if title == "" {
		fmt.Println(r.paint(ansiSilver, top))
	} else {
		t := "[" + title + "]"
		if utf8.RuneCountInString(t) > inner-6 {
			t = truncateRunes(t, inner-6)
		}
		fill := inner - 1 - utf8.RuneCountInString(t)
		if fill < 0 {
			fill = 0
		}
		fmt.Println(r.paint(ansiSilver, "\u2554\u2550") + r.paint(ansiGold+ansiBold, t) + r.paint(ansiSilver, strings.Repeat("\u2550", fill)+"\u2557"))
	}

	blank := r.paint(ansiSilver, "\u2551") + strings.Repeat(" ", inner) + r.paint(ansiSilver, "\u2551")
	fmt.Println(blank)
	for _, line := range body {
		pad := inner - 2 - utf8.RuneCountInString(line)
		if pad < 0 {
			pad = 0
		}
		fmt.Println(r.paint(ansiSilver, "\u2551") + "  " + r.paint(ansiParch, line) + strings.Repeat(" ", pad) + r.paint(ansiSilver, "\u2551"))
	}
	fmt.Println(blank)
	fmt.Println(r.paint(ansiSilver, bottom))
	fmt.Println()
}

func isHeaderLine(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	if max < 2 {
		return ""
	}
	runes := []rune(s)
	return string(runes[:max-1]) + "\u2026"
}

// wrapText word-wraps on runes, honouring explicit newlines and hard-breaking
// words longer than the width.
func wrapText(s string, width int) []string {
	if width < 10 {
		width = 10
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		para = strings.TrimRight(para, " \t")
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		line := ""
		for _, word := range strings.Fields(para) {
			for utf8.RuneCountInString(word) > width {
				if line != "" {
					out = append(out, line)
					line = ""
				}
				runes := []rune(word)
				out = append(out, string(runes[:width]))
				word = string(runes[width:])
			}
			switch {
			case line == "":
				line = word
			case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) <= width:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
