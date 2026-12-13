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
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	defaultSystemPrompt = "You are a terse, helpful assistant at a tabletop RPG table."
	maxToolOutput       = 8000
	httpTimeout         = 300 * time.Second
)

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
	AllowCommands    bool     `json:"allow_commands"`          // expose run_command
	AllowDice        *bool    `json:"allow_dice,omitempty"`    // expose roll (default true)
	CommandTimeout   int      `json:"command_timeout_seconds"` // default 30
	MaxToolRounds    int      `json:"max_tool_rounds"`         // default 6
	HistoryFile      string   `json:"history_file,omitempty"`  // e.g. history.json
	Shell            string   `json:"shell,omitempty"`         // cmd | powershell | sh
	Style            string   `json:"style,omitempty"`         // color | plain (auto when empty)
	Width            int      `json:"width,omitempty"`         // frame width, default 78
}

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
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
	flag.Parse()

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

	render := newRenderer(cfg.Style, cfg.Width)

	messages := []Message{{Role: "system", Content: cfg.SystemPrompt}}
	tools := buildTools(cfg)

	render.Banner(cfg.Model, path)

	reader := bufio.NewReader(os.Stdin)
	for {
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
func converse(cfg Config, tools []Tool, messages *[]Message, onTool func(name, result string)) (string, error) {
	nudges := 0
	rolledThisTurn := false
	for round := 0; round <= cfg.MaxToolRounds; round++ {
		msg, err := chat(cfg, *messages, tools)
		if err != nil {
			return "", err
		}
		*messages = append(*messages, msg)

		if len(msg.ToolCalls) == 0 {
			// The model answered without rolling. Cheap models do this under
			// pressure; bounce it back rather than trusting the prompt.
			if cfg.RequireRoll && !rolledThisTurn && nudges < 2 && strings.TrimSpace(msg.Content) != "" {
				nudges++
				*messages = append(*messages, Message{
					Role:    "user",
					Content: "[system] You replied without calling the roll tool. Call roll first, read the result, then answer exactly as your instructions require.",
				})
				continue
			}
			return msg.Content, nil
		}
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
	return "", fmt.Errorf("gave up after %d tool rounds", cfg.MaxToolRounds)
}

func chat(cfg Config, messages []Message, tools []Tool) (Message, error) {
	url := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"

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

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return Message{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	client := &http.Client{Timeout: httpTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return Message{}, err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Message{}, fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, url, clip(string(data), 800))
	}

	var parsed chatResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return Message{}, fmt.Errorf("unreadable response: %v (%s)", err, clip(string(data), 800))
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return Message{}, fmt.Errorf("api error: %s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return Message{}, fmt.Errorf("no choices in response (%s)", clip(string(data), 800))
	}
	return parsed.Choices[0].Message, nil
}

func buildTools(cfg Config) []Tool {
	var tools []Tool

	if cfg.AllowDice == nil || *cfg.AllowDice {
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

	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Sprintf("error: timed out after %ds", cfg.CommandTimeout)
		}
		if text == "" {
			text = err.Error()
		}
	}
	if text == "" {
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
	fmt.Println("commands:")
	fmt.Println("  /help          this text")
	fmt.Println("  /clear         drop the conversation, keep the system prompt")
	fmt.Println("  /exit /quit    leave (writes history_file if configured)")
	fmt.Println()
	fmt.Println("tools exposed to the model:")
	if cfg.AllowDice == nil || *cfg.AllowDice {
		fmt.Println("  roll           dice notation: 1d20, 2d6+3")
	}
	if cfg.AllowCommands {
		fmt.Println("  run_command    shell on this machine, timeout", cfg.CommandTimeout, "s")
	}
	fmt.Println()
}

func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	head := limit * 3 / 4
	tail := limit - head
	return s[:head] + fmt.Sprintf("\n... (%d bytes truncated) ...\n", len(s)-limit) + s[len(s)-tail:]
}
