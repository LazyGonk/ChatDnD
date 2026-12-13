package main

import (
	"regexp"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipKeepsValidUTF8(t *testing.T) {
	out := clip(strings.Repeat("é", 1000), 101)
	if !utf8.ValidString(out) {
		t.Fatal("clip produced invalid utf8")
	}
	if !strings.Contains(out, "truncated") {
		t.Fatal("missing truncation marker")
	}
}

func TestClipShortInputUntouched(t *testing.T) {
	if got := clip("short", 100); got != "short" {
		t.Fatalf("got %q", got)
	}
}

func TestRollDiceValid(t *testing.T) {
	for _, expr := range []string{"1d20", "2d6+3", "d8-1", "4d6", "100d1000", "1D20", " 1d6 "} {
		out, err := rollDice(expr)
		if err != nil {
			t.Fatalf("rollDice(%q): %v", expr, err)
		}
		if !strings.Contains(out, "=") {
			t.Fatalf("rollDice(%q) = %q, want a total", expr, out)
		}
	}
}

func TestRollDiceInvalid(t *testing.T) {
	for _, expr := range []string{"", "nope", "0d6", "101d6", "1d1", "1d1001", "1d6++2", "d"} {
		if out, err := rollDice(expr); err == nil {
			t.Fatalf("rollDice(%q) = %q, want an error", expr, out)
		}
	}
}

func TestRollDiceModifiers(t *testing.T) {
	plus, err := rollDice("1d2+5")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plus, "+5") {
		t.Fatalf("missing positive modifier: %q", plus)
	}
	minus, err := rollDice("1d2-5")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(minus, "-5") {
		t.Fatalf("missing negative modifier: %q", minus)
	}
}

func TestExecuteTool(t *testing.T) {
	diceOff := false
	calls := []struct {
		name string
		cfg  Config
		call ToolCall
		want string
	}{
		{
			name: "roll",
			cfg:  Config{},
			call: ToolCall{Function: FunctionCall{Name: "roll", Arguments: `{"dice":"1d6"}`}},
			want: "1d6",
		},
		{
			name: "roll disabled",
			cfg:  Config{AllowDice: &diceOff},
			call: ToolCall{Function: FunctionCall{Name: "roll", Arguments: `{"dice":"1d6"}`}},
			want: "error: roll is disabled",
		},
		{
			name: "roll bad arguments",
			cfg:  Config{},
			call: ToolCall{Function: FunctionCall{Name: "roll", Arguments: `{`}},
			want: "bad arguments",
		},
		{
			name: "roll bad dice",
			cfg:  Config{},
			call: ToolCall{Function: FunctionCall{Name: "roll", Arguments: `{"dice":"hello"}`}},
			want: "error: cannot parse",
		},
		{
			name: "command disabled",
			cfg:  Config{},
			call: ToolCall{Function: FunctionCall{Name: "run_command", Arguments: `{"command":"echo hi"}`}},
			want: "error: run_command is disabled",
		},
		{
			name: "unknown tool",
			cfg:  Config{},
			call: ToolCall{Function: FunctionCall{Name: "shenanigans", Arguments: `{}`}},
			want: "error: unknown tool",
		},
	}

	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			if got := executeTool(tc.cfg, tc.call); !strings.Contains(got, tc.want) {
				t.Fatalf("got %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

func TestRunCommandReportsExitStatus(t *testing.T) {
	line := "exit 3"
	if runtime.GOOS == "windows" {
		line = "exit /b 3"
	}
	out := runCommand(Config{CommandTimeout: 5}, line)
	if !strings.Contains(out, "exit status 3") {
		t.Fatalf("got %q", out)
	}
}

func TestRunCommandOutput(t *testing.T) {
	out := runCommand(Config{CommandTimeout: 5}, "echo hello")
	if !strings.Contains(out, "hello") {
		t.Fatalf("got %q", out)
	}
}

func TestRunCommandEmpty(t *testing.T) {
	if got := runCommand(Config{CommandTimeout: 5}, "  "); got != "error: empty command" {
		t.Fatalf("got %q", got)
	}
}

func TestShellInvocation(t *testing.T) {
	for shell, want := range map[string]string{
		"cmd":        "cmd",
		"powershell": "powershell",
		"pwsh":       "powershell",
		"sh":         "/bin/sh",
		"bash":       "/bin/sh",
	} {
		name, args := shellInvocation(shell, "echo hi")
		if name != want {
			t.Fatalf("shellInvocation(%q) = %q, want %q", shell, name, want)
		}
		if len(args) == 0 || args[len(args)-1] != "echo hi" {
			t.Fatalf("shellInvocation(%q) args = %v", shell, args)
		}
	}

	name, _ := shellInvocation("", "echo hi")
	want := "/bin/sh"
	if runtime.GOOS == "windows" {
		want = "cmd"
	}
	if name != want {
		t.Fatalf("auto shell = %q, want %q", name, want)
	}
}

func TestTrimKeepsToolPair(t *testing.T) {
	messages := []Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: strings.Repeat("x", 500)},
		{Role: "assistant", ToolCalls: []ToolCall{{
			ID:       "1",
			Type:     "function",
			Function: FunctionCall{Name: "roll", Arguments: `{"dice":"1d20"}`},
		}}},
		{Role: "tool", ToolCallID: "1", Content: "1d20: 10 = 10"},
		{Role: "user", Content: "next"},
		{Role: "assistant", Content: "answer"},
	}
	got := trimHistory(messages, 120)
	if len(got[1].ToolCalls) == 0 {
		t.Fatalf("cut orphaned the tool reply: %+v", got)
	}
	if got[2].Role != "tool" {
		t.Fatalf("tool reply not kept with its call: %+v", got)
	}
}

func TestTrimDropsOldTurns(t *testing.T) {
	messages := []Message{
		{Role: "system", Content: "s"},
		{Role: "user", Content: strings.Repeat("a", 1000)},
		{Role: "assistant", Content: "old"},
		{Role: "user", Content: "new"},
		{Role: "assistant", Content: "reply"},
	}
	got := trimHistory(messages, 100)
	if got[0].Role != "system" {
		t.Fatal("lost the system prompt")
	}
	if got[1].Role != "user" || got[1].Content != "new" {
		t.Fatalf("unexpected tail: %+v", got)
	}
}

func TestTrimDisabledBudget(t *testing.T) {
	messages := []Message{
		{Role: "system", Content: "s"},
		{Role: "user", Content: strings.Repeat("a", 1000)},
	}
	if got := trimHistory(messages, 0); len(got) != len(messages) {
		t.Fatalf("budget 0 trimmed history: %d messages", len(got))
	}
}

func TestVersionFormat(t *testing.T) {
	pattern := regexp.MustCompile(`^\d+\.\d+\.\d+(?:[-.][0-9A-Za-z.-]+)?$`)
	if !pattern.MatchString(version) {
		t.Fatalf("version %q is not semver-like", version)
	}
	if got, want := versionLabel(), "ChatDnD v"+version; got != want {
		t.Fatalf("versionLabel() = %q, want %q", got, want)
	}
}

func TestMessageSize(t *testing.T) {
	if got := messageSize(Message{}); got != 16 {
		t.Fatalf("empty message size = %d, want 16", got)
	}
	small := messageSize(Message{Role: "user", Content: "hi"})
	large := messageSize(Message{Role: "user", Content: strings.Repeat("x", 100)})
	if large <= small {
		t.Fatalf("expected larger message to have larger size: %d vs %d", large, small)
	}
}
