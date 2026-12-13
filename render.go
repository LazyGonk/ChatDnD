package main

import (
	"fmt"
	"os"
	"strings"
	"unicode"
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
func (r *Renderer) Banner(label, model, configPath string) {
	if !r.Color {
		fmt.Printf("%s - %s  (config: %s)\n", label, model, configPath)
		fmt.Println("/help for commands, /exit to quit")
		fmt.Println()
		return
	}

	inner := 46
	if maxInner := r.Width - 5; inner > maxInner {
		inner = maxInner
	}
	center := func(s string, w int) string {
		n := displayWidth(s)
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
	fmt.Println("   " + r.paint(ansiDim, fmt.Sprintf("%s  \u00b7  %s  \u00b7  %s", label, model, configPath)))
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

	r.printNotes(notes)

	if !r.Color {
		fmt.Printf("\n%s\n\n", text)
		return
	}

	lines := wrapText(text, r.Width-6)
	title := ""
	if len(lines) > 0 && isHeaderLine(lines[0]) {
		title = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(lines[0]), "["), "]")
		lines = lines[1:]
	}
	r.window(title, lines)
}

// printNotes shows tool results, indenting any extra lines so multi-line
// command output does not wreck the layout.
func (r *Renderer) printNotes(notes []string) {
	for _, n := range notes {
		lines := strings.Split(strings.TrimRight(n, "\r\n"), "\n")
		for i, line := range lines {
			switch {
			case !r.Color && i == 0:
				fmt.Printf("  [%s]\n", line)
			case !r.Color:
				fmt.Printf("    %s\n", line)
			case i == 0:
				fmt.Println("   " + r.paint(ansiDim+ansiCyan, "\u25b8 "+line))
			default:
				fmt.Println("     " + r.paint(ansiDim, line))
			}
		}
	}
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
	if title == "" {
		fmt.Println(r.paint(ansiSilver, "\u2554"+strings.Repeat("\u2550", inner)+"\u2557"))
	} else {
		t := "[" + title + "]"
		if displayWidth(t) > inner-6 {
			t = truncateWidth(t, inner-6)
		}
		fill := inner - 1 - displayWidth(t)
		if fill < 0 {
			fill = 0
		}
		fmt.Println(r.paint(ansiSilver, "\u2554\u2550") + r.paint(ansiGold+ansiBold, t) + r.paint(ansiSilver, strings.Repeat("\u2550", fill)+"\u2557"))
	}
	bottom := "\u255a" + strings.Repeat("\u2550", inner) + "\u255d"

	blank := r.paint(ansiSilver, "\u2551") + strings.Repeat(" ", inner) + r.paint(ansiSilver, "\u2551")
	fmt.Println(blank)
	for _, line := range body {
		pad := inner - 2 - displayWidth(line)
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

func truncateWidth(s string, max int) string {
	if displayWidth(s) <= max {
		return s
	}
	if max < 2 {
		return ""
	}
	head, _ := cutToWidth(s, max-1)
	return head + "\u2026"
}

// displayWidth approximates terminal columns. It handles the common wide
// (CJK, Hangul, fullwidth, emoji) ranges without pulling in a dependency.
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runeWidth(r)
	}
	return n
}

func runeWidth(r rune) int {
	switch {
	case r == 0, r < 32, r >= 0x7f && r < 0xa0:
		return 0
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r), unicode.Is(unicode.Cf, r):
		return 0
	case isWideRune(r):
		return 2
	default:
		return 1
	}
}

func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f, // Hangul Jamo
		r >= 0x2e80 && r <= 0x303e,   // CJK radicals, Kangxi
		r >= 0x3041 && r <= 0x33ff,   // Hiragana .. CJK compatibility
		r >= 0x3400 && r <= 0x4dbf,   // CJK extension A
		r >= 0x4e00 && r <= 0x9fff,   // CJK unified ideographs
		r >= 0xa000 && r <= 0xa4cf,   // Yi
		r >= 0xa960 && r <= 0xa97f,   // Hangul Jamo extension A
		r >= 0xac00 && r <= 0xd7a3,   // Hangul syllables
		r >= 0xf900 && r <= 0xfaff,   // CJK compatibility ideographs
		r >= 0xfe10 && r <= 0xfe19,   // vertical forms
		r >= 0xfe30 && r <= 0xfe6f,   // CJK compatibility forms
		r >= 0xff00 && r <= 0xff60,   // fullwidth forms
		r >= 0xffe0 && r <= 0xffe6,   // fullwidth signs
		r >= 0x1f300 && r <= 0x1f64f, // emoji
		r >= 0x1f900 && r <= 0x1f9ff, // supplemental emoji
		r >= 0x20000 && r <= 0x3fffd: // CJK extension B and beyond
		return true
	}
	return false
}

// cutToWidth splits s after at most width columns, always consuming at least
// one rune so callers cannot loop forever on a single wide character.
func cutToWidth(s string, width int) (head, rest string) {
	used := 0
	for i, r := range s {
		w := runeWidth(r)
		if used > 0 && used+w > width {
			return s[:i], s[i:]
		}
		used += w
		if used >= width {
			_, size := utf8.DecodeRuneInString(s[i:])
			return s[:i+size], s[i+size:]
		}
	}
	return s, ""
}

// wrapText word-wraps on display width, honouring explicit newlines and
// hard-breaking words longer than the width.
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
		lineWidth := 0
		for _, word := range strings.Fields(para) {
			for displayWidth(word) > width {
				if line != "" {
					out = append(out, line)
					line = ""
					lineWidth = 0
				}
				head, rest := cutToWidth(word, width)
				out = append(out, head)
				word = rest
			}
			w := displayWidth(word)
			switch {
			case line == "":
				line = word
				lineWidth = w
			case lineWidth+1+w <= width:
				line += " " + word
				lineWidth += 1 + w
			default:
				out = append(out, line)
				line = word
				lineWidth = w
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
