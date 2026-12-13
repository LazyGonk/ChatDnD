// ChatDnD is a minimal, self-contained chat bot: one binary, one JSON config,
// a fully configurable system prompt, and tools for the table (dice + shell).
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	defaultSystemPrompt   = "You are a terse, helpful assistant at a tabletop RPG table."
	maxToolOutput         = 8000
	defaultRequestTimeout = 300 * time.Second
	defaultHistoryChars   = 120000
	maxChatAttempts       = 3
)

// httpClient is shared so connections are reused across turns. Timeouts are
// applied per request via context so they can come from the config.
var httpClient = &http.Client{}

// Config is the entire configuration surface. Everything the bot says or does
// is driven by this file; there is no built-in persona.
type Config struct {
	BaseURL          string   `json:"base_url"`                     // e.g. https://api.mistral.ai/v1
	APIKey           string   `json:"api_key"`                      // sent as Authorization: Bearer
	Model            string   `json:"model"`                        // e.g. mistral-large-latest
	SystemPrompt     string   `json:"system_prompt"`                // replaces the prompt entirely
	SystemPromptFile string   `json:"system_prompt_file,omitempty"` // load the prompt from a text file
	RequireRoll      bool     `json:"require_roll"`                 // bounce an answer that skipped roll
	Temperature      *float64 `json:"temperature,omitempty"`
	MaxTokens        int      `json:"max_tokens,omitempty"`
	AllowCommands    bool     `json:"allow_commands"`                    // expose run_command
	AllowDice        *bool    `json:"allow_dice,omitempty"`              // expose roll (default true)
	CommandTimeout   int      `json:"command_timeout_seconds"`           // default 30
	MaxToolRounds    int      `json:"max_tool_rounds"`                   // default 6
	RequestTimeout   int      `json:"request_timeout_seconds,omitempty"` // default 300
	MaxHistoryChars  int      `json:"max_history_chars,omitempty"`       // default 120000, <=0 disables trimming
	HistoryFile      string   `json:"history_file,omitempty"`            // e.g. history.json
	Shell            string   `json:"shell,omitempty"`                   // cmd | powershell | sh
	Style            string   `json:"style,omitempty"`                   // color | plain (auto when empty)
	Width            int      `json:"width,omitempty"`                   // frame width, default 78
}

type Message struct {
	Role         string     `json:"role"`
	Content      string     `json:"content,omitempty"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID   string     `json:"tool_call_id,omitempty"`
	FinishReason string     `json:"-"` // diagnostics only, never sent back
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Tool struct {
	Type     string      `json:"type"`
	Function ToolFuncDef `json:"function"`
}

type ToolFuncDef struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Parameters  interface{} `json:"parameters"`
}

type chatResponse struct {
	Choices []struct {
		Message      Message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func main() {
	initConsole()

	cfgPath := flag.String("config", "", "path to config.json (default: config.json next to the executable)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(versionLabel())
		return
	}

	path := *cfgPath
	if path == "" {
		path = defaultConfigPath()
	}

	cfg, err := loadConfig(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		fmt.Fprintln(os.Stderr, "create config.json from config.example.json next to the binary")
		os.Exit(1)
	}
	if cfg.SystemPrompt == "" {
		cfg.SystemPrompt = defaultSystemPrompt
	}
	if cfg.CommandTimeout <= 0 {
		cfg.CommandTimeout = 30
	}
	if cfg.MaxToolRounds <= 0 {
		cfg.MaxToolRounds = 6
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = int(defaultRequestTimeout / time.Second)
	}
	if cfg.MaxHistoryChars == 0 {
		cfg.MaxHistoryChars = defaultHistoryChars
	}

	render := newRenderer(cfg.Style, cfg.Width)

	messages := []Message{{Role: "system", Content: cfg.SystemPrompt}}
	tools := buildTools(cfg)

	// Keep a snapshot so Ctrl+C can still write the transcript, even while a
	// request is in flight.
	var latest atomic.Value
	latest.Store(copyMessages(messages))
	installInterruptHandler(func() {
		saveHistory(cfg, latest.Load().([]Message))
	})

	render.Banner(versionLabel(), cfg.Model, path)

	reader := bufio.NewReader(os.Stdin)
	for {
		latest.Store(copyMessages(messages))
		render.Prompt()
		line, readErr := reader.ReadString('\n')
		input := strings.TrimSpace(line)

		if readErr != nil && input == "" {
			break
		}
		if input == "" {
			continue
		}

		switch strings.ToLower(input) {
		case "/exit", "/quit":
			saveHistory(cfg, messages)
			render.Note("farewell, wanderer.")
			return
		case "/clear":
			messages = []Message{{Role: "system", Content: cfg.SystemPrompt}}
			render.Note("(scroll cleared, the tale begins anew)")
			continue
		case "/help":
			printHelp(cfg)
			continue
		}

		messages = append(messages, Message{Role: "user", Content: input})
		var notes []string
		reply, convErr := converse(cfg, tools, &messages, func(name, result string) {
			notes = append(notes, result)
		})
		if convErr != nil {
			render.Error(convErr.Error())
			continue
		}
		render.Reply(reply, notes)
	}
	saveHistory(cfg, messages)
}

// converse drives one turn, including any tool calls the model asks for.
// MaxToolRounds bounds tool execution rounds; one extra request is always
// allowed so the model can answer after its final tool result.
func converse(cfg Config, tools []Tool, messages *[]Message, onTool func(name, result string)) (string, error) {
	if cfg.MaxToolRounds <= 0 {
		cfg.MaxToolRounds = 6
	}
	nudges := 0
	toolRounds := 0
	rolledThisTurn := false
	for {
		msg, err := chat(cfg, *messages, tools)
		if err != nil {
			return "", err
		}
		*messages = append(*messages, msg)

		if len(msg.ToolCalls) == 0 {
			if strings.TrimSpace(msg.Content) == "" {
				// Drop the empty assistant message: some APIs reject it on the
				// next turn, and it tells the user nothing.
				*messages = (*messages)[:len(*messages)-1]
				if msg.FinishReason == "length" {
					return "", fmt.Errorf("model returned no text (finish_reason: length) - raise max_tokens")
				}
				reason := strings.TrimSpace(msg.FinishReason)
				if reason == "" {
					reason = "unknown"
				}
				return "", fmt.Errorf("model returned no text (finish_reason: %s)", reason)
			}
			// The model answered without rolling. Cheap models do this under
			// pressure; bounce it back rather than trusting the prompt.
			if cfg.RequireRoll && !rolledThisTurn && nudges < 2 {
				nudges++
				*messages = append(*messages, Message{
					Role:    "user",
					Content: "That answer did not call the roll tool. Roll first, read the result, then answer exactly as your instructions require.",
				})
				continue
			}
			return msg.Content, nil
		}

		if toolRounds >= cfg.MaxToolRounds {
			return "", fmt.Errorf("gave up after %d tool rounds", cfg.MaxToolRounds)
		}
		toolRounds++

		for _, tc := range msg.ToolCalls {
			if tc.Function.Name == "roll" {
				rolledThisTurn = true
			}
			result := executeTool(cfg, tc)
			if onTool != nil {
				onTool(tc.Function.Name, result)
			}
			*messages = append(*messages, Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    result,
			})
		}
	}
}

func chat(cfg Config, messages []Message, tools []Tool) (Message, error) {
	url := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"

	if cfg.MaxHistoryChars > 0 {
		messages = trimHistory(messages, cfg.MaxHistoryChars)
	}

	payload := map[string]interface{}{
		"model":    cfg.Model,
		"messages": messages,
		"stream":   false,
	}
	if len(tools) > 0 {
		payload["tools"] = tools
	}
	if cfg.Temperature != nil {
		payload["temperature"] = *cfg.Temperature
	}
	if cfg.MaxTokens > 0 {
		payload["max_tokens"] = cfg.MaxTokens
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return Message{}, err
	}

	timeout := defaultRequestTimeout
	if cfg.RequestTimeout > 0 {
		timeout = time.Duration(cfg.RequestTimeout) * time.Second
	}

	var lastErr error
	for attempt := 1; attempt <= maxChatAttempts; attempt++ {
		if attempt > 1 {
			time.Sleep(time.Duration(attempt-1) * 700 * time.Millisecond)
		}
		msg, retry, err := postChat(cfg, url, body, timeout)
		if err == nil {
			return msg, nil
		}
		lastErr = err
		if !retry {
			return Message{}, err
		}
	}
	return Message{}, fmt.Errorf("%w (after %d attempts)", lastErr, maxChatAttempts)
}

// postChat performs one request. It reports whether the failure looks
// transient so chat can retry with backoff.
func postChat(cfg Config, url string, body []byte, timeout time.Duration) (Message, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Message{}, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		// A timeout is usually worth surfacing rather than spending another
		// full timeout on the same request.
		return Message{}, ctx.Err() == nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return Message{}, true, err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, url, clip(string(data), 800))
		return Message{}, retryableStatus(resp.StatusCode), err
	}

	var parsed chatResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return Message{}, false, fmt.Errorf("unreadable response: %v (%s)", err, clip(string(data), 800))
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return Message{}, false, fmt.Errorf("api error: %s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return Message{}, false, fmt.Errorf("no choices in response (%s)", clip(string(data), 800))
	}
	msg := parsed.Choices[0].Message
	msg.FinishReason = parsed.Choices[0].FinishReason
	return msg, false, nil
}

func retryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

// trimHistory keeps the system prompt and the newest messages that fit the
// budget, measured as bytes of message content (a rough token proxy). It never
// separates an assistant tool_calls message from its tool replies.
func trimHistory(messages []Message, budget int) []Message {
	if budget <= 0 || len(messages) <= 2 {
		return messages
	}
	total := messageSize(messages[0])
	start := len(messages)
	for i := len(messages) - 1; i >= 1; i-- {
		size := messageSize(messages[i])
		if start != len(messages) && total+size > budget {
			break
		}
		total += size
		start = i
	}
	// If the cut lands on a tool reply, walk back to the assistant message
	// that requested it so the pair stays together.
	for start > 1 && messages[start].Role == "tool" {
		start--
	}
	// Avoid starting on a bare assistant reply whose user prompt was trimmed.
	if start < len(messages)-1 && messages[start].Role == "assistant" && len(messages[start].ToolCalls) == 0 {
		start++
	}
	if start <= 1 {
		return messages
	}
	trimmed := make([]Message, 0, len(messages)-start+1)
	trimmed = append(trimmed, messages[0])
	trimmed = append(trimmed, messages[start:]...)
	return trimmed
}

func messageSize(m Message) int {
	n := len(m.Role) + len(m.Content) + len(m.ToolCallID) + 16
	for _, tc := range m.ToolCalls {
		n += len(tc.ID) + len(tc.Function.Name) + len(tc.Function.Arguments) + 16
	}
	return n
}

func copyMessages(messages []Message) []Message {
	out := make([]Message, len(messages))
	copy(out, messages)
	return out
}

// installInterruptHandler saves the transcript on Ctrl+C, which would
// otherwise terminate the process before saveHistory runs.
func installInterruptHandler(onInterrupt func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	go func() {
		<-signals
		onInterrupt()
		fmt.Fprintln(os.Stderr)
		os.Exit(0)
	}()
}

func diceEnabled(cfg Config) bool {
	return cfg.AllowDice == nil || *cfg.AllowDice
}

func buildTools(cfg Config) []Tool {
	var tools []Tool

	if diceEnabled(cfg) {
		tools = append(tools, Tool{
			Type: "function",
			Function: ToolFuncDef{
				Name: "roll",
				Description: "Roll dice. Accepts standard notation like 1d20, 2d6+3, d8-1, 4d6. " +
					"Use this for every dice roll instead of doing arithmetic yourself.",
				Parameters: map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"dice": map[string]interface{}{
							"type":        "string",
							"description": "Dice expression, e.g. 1d20 or 2d6+3",
						},
					},
					"required": []string{"dice"},
				},
			},
		})
	}

	if cfg.AllowCommands {
		tools = append(tools, Tool{
			Type: "function",
			Function: ToolFuncDef{
				Name: "run_command",
				Description: fmt.Sprintf("Run a shell command on this machine (%s) and return stdout+stderr. "+
					"Keep commands non-interactive. Prefer the roll tool for dice.",
					shellDescription(cfg)),
				Parameters: map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"command": map[string]interface{}{
							"type":        "string",
							"description": "Command line to execute",
						},
					},
					"required": []string{"command"},
				},
			},
		})
	}

	return tools
}

func executeTool(cfg Config, tc ToolCall) string {
	switch tc.Function.Name {
	case "roll":
		// Tools are hidden from the request when disabled, but a model can
		// still emit a call for one; refuse instead of executing it.
		if !diceEnabled(cfg) {
			return "error: roll is disabled"
		}
		var args struct {
			Dice string `json:"dice"`
		}
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			return "error: bad arguments: " + err.Error()
		}
		out, err := rollDice(args.Dice)
		if err != nil {
			return "error: " + err.Error()
		}
		return out

	case "run_command":
		if !cfg.AllowCommands {
			return "error: run_command is disabled"
		}
		var args struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
			return "error: bad arguments: " + err.Error()
		}
		return runCommand(cfg, args.Command)

	default:
		return "error: unknown tool " + tc.Function.Name
	}
}

var dicePattern = regexp.MustCompile(`(?i)^\s*(\d{0,3})\s*d\s*(\d{1,4})\s*(?:([+-])\s*(\d{1,4}))?\s*$`)

func rollDice(expr string) (string, error) {
	m := dicePattern.FindStringSubmatch(expr)
	if m == nil {
		return "", fmt.Errorf("cannot parse %q, use notation like 1d20 or 2d6+3", expr)
	}

	count := 1
	if m[1] != "" {
		count, _ = strconv.Atoi(m[1])
	}
	sides, _ := strconv.Atoi(m[2])
	if count < 1 || count > 100 {
		return "", fmt.Errorf("dice count must be 1-100")
	}
	if sides < 2 || sides > 1000 {
		return "", fmt.Errorf("dice sides must be 2-1000")
	}

	rolls := make([]string, count)
	total := 0
	for i := 0; i < count; i++ {
		r := rand.Intn(sides) + 1
		rolls[i] = strconv.Itoa(r)
		total += r
	}

	modifier := 0
	if m[3] != "" {
		modifier, _ = strconv.Atoi(m[4])
		if m[3] == "-" {
			modifier = -modifier
		}
	}

	label := strings.TrimSpace(expr)
	if modifier == 0 {
		return fmt.Sprintf("%s: %s = %d", label, strings.Join(rolls, " + "), total), nil
	}
	return fmt.Sprintf("%s: %s = %d %+d = %d", label, strings.Join(rolls, " + "), total, modifier, total+modifier), nil
}

func runCommand(cfg Config, line string) string {
	if strings.TrimSpace(line) == "" {
		return "error: empty command"
	}

	name, args := shellInvocation(cfg.Shell, line)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.CommandTimeout)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimRight(string(out), "\r\n")

	status := ""
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Sprintf("error: timed out after %ds", cfg.CommandTimeout)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			status = fmt.Sprintf("exit status %d", exitErr.ExitCode())
		} else if text == "" {
			text = err.Error()
		}
	}

	switch {
	case status != "" && text != "":
		text = status + "\n" + text
	case status != "":
		text = status
	case text == "":
		return "(no output)"
	}
	return clip(strings.ToValidUTF8(text, "?"), maxToolOutput)
}

func shellInvocation(shell, line string) (string, []string) {
	switch strings.ToLower(strings.TrimSpace(shell)) {
	case "cmd":
		return "cmd", []string{"/c", line}
	case "powershell", "pwsh":
		return "powershell", []string{"-NoProfile", "-NonInteractive", "-Command", line}
	case "sh", "bash":
		return "/bin/sh", []string{"-c", line}
	}
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/c", line}
	}
	return "/bin/sh", []string{"-c", line}
}

func shellDescription(cfg Config) string {
	switch strings.ToLower(strings.TrimSpace(cfg.Shell)) {
	case "cmd":
		return "cmd.exe"
	case "powershell", "pwsh":
		return "PowerShell"
	case "sh", "bash":
		return "sh"
	}
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	return "sh"
}

func loadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if cfg.BaseURL == "" {
		return Config{}, fmt.Errorf("%s: base_url is required", path)
	}
	if cfg.Model == "" {
		return Config{}, fmt.Errorf("%s: model is required", path)
	}
	if cfg.SystemPromptFile != "" {
		p := cfg.SystemPromptFile
		if !filepath.IsAbs(p) {
			p = filepath.Join(filepath.Dir(path), p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return Config{}, fmt.Errorf("system_prompt_file: %w", err)
		}
		cfg.SystemPrompt = string(data)
	}
	// Resolve the transcript next to the config file, matching how
	// system_prompt_file behaves, so -config from another directory still
	// writes history where the user expects it.
	if cfg.HistoryFile != "" && !filepath.IsAbs(cfg.HistoryFile) {
		cfg.HistoryFile = filepath.Join(filepath.Dir(path), cfg.HistoryFile)
	}
	return cfg, nil
}

func defaultConfigPath() string {
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "config.json")
		if _, statErr := os.Stat(candidate); statErr == nil {
			return candidate
		}
	}
	return "config.json"
}

func saveHistory(cfg Config, messages []Message) {
	if cfg.HistoryFile == "" || len(messages) <= 1 {
		return
	}
	data, err := json.MarshalIndent(messages, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(cfg.HistoryFile, data, 0o600)
}

func printHelp(cfg Config) {
	fmt.Println(versionLabel())
	fmt.Println()
	fmt.Println("commands:")
	fmt.Println("  /help          this text")
	fmt.Println("  /clear         drop the conversation, keep the system prompt")
	fmt.Println("  /exit /quit    leave (writes history_file if configured)")
	fmt.Println()
	fmt.Println("tools exposed to the model:")
	if diceEnabled(cfg) {
		fmt.Println("  roll           dice notation: 1d20, 2d6+3")
	}
	if cfg.AllowCommands {
		fmt.Println("  run_command    shell on this machine, timeout", cfg.CommandTimeout, "s")
	}
	fmt.Println()
}

// clip trims to roughly limit bytes without cutting a UTF-8 rune in half.
func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	head := limit * 3 / 4
	for head > 0 && !utf8.RuneStart(s[head]) {
		head--
	}
	start := len(s) - (limit - head)
	if start < head {
		start = head
	}
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[:head] + fmt.Sprintf("\n... (%d bytes truncated) ...\n", len(s)-limit) + s[start:]
}
