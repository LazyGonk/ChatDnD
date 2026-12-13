package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfigJSON(t *testing.T, dir string, cfg map[string]interface{}) string {
	t.Helper()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfigMinimal(t *testing.T) {
	dir := t.TempDir()
	path := writeConfigJSON(t, dir, map[string]interface{}{
		"base_url": "https://example.test/v1",
		"model":    "test-model",
	})

	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://example.test/v1" {
		t.Fatalf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.Model != "test-model" {
		t.Fatalf("Model = %q", cfg.Model)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	dir := t.TempDir()

	if _, err := loadConfig(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("expected an error for a missing config")
	}

	tests := []struct {
		name string
		body string
		want string
	}{
		{"invalid json", `{`, ""},
		{"missing base_url", `{"model":"m"}`, "base_url"},
		{"missing model", `{"base_url":"https://example.test/v1"}`, "model"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := loadConfig(path)
			if err == nil {
				t.Fatal("expected an error")
			}
			if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadConfigResolvesRelativePaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "prompt.txt"), []byte("be terse"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := writeConfigJSON(t, dir, map[string]interface{}{
		"base_url":           "https://example.test/v1",
		"model":              "test-model",
		"system_prompt_file": "prompt.txt",
		"history_file":       "history.json",
	})

	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SystemPrompt != "be terse" {
		t.Fatalf("SystemPrompt = %q", cfg.SystemPrompt)
	}
	if want := filepath.Join(dir, "history.json"); cfg.HistoryFile != want {
		t.Fatalf("HistoryFile = %q, want %q", cfg.HistoryFile, want)
	}
}

func TestLoadConfigKeepsAbsoluteHistoryPath(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "history.json")
	dir := t.TempDir()
	path := writeConfigJSON(t, dir, map[string]interface{}{
		"base_url":     "https://example.test/v1",
		"model":        "test-model",
		"history_file": abs,
	})

	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HistoryFile != abs {
		t.Fatalf("HistoryFile = %q, want %q", cfg.HistoryFile, abs)
	}
}

func toolNames(tools []Tool) string {
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Function.Name
	}
	return strings.Join(names, ",")
}

func TestBuildTools(t *testing.T) {
	diceOff := false
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{"default", Config{}, "roll"},
		{"commands enabled", Config{AllowCommands: true}, "roll,run_command"},
		{"dice disabled", Config{AllowDice: &diceOff}, ""},
		{"dice disabled, commands enabled", Config{AllowDice: &diceOff, AllowCommands: true}, "run_command"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolNames(buildTools(tc.cfg)); got != tc.want {
				t.Fatalf("tools = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSaveHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	messages := []Message{
		{Role: "system", Content: "s"},
		{Role: "user", Content: "hello"},
	}

	saveHistory(Config{HistoryFile: path}, messages)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []Message
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Content != "hello" {
		t.Fatalf("unexpected history: %+v", got)
	}
}

func TestSaveHistorySkips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")

	saveHistory(Config{HistoryFile: path}, []Message{{Role: "system", Content: "s"}})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("history written for a single system message")
	}

	saveHistory(Config{}, []Message{{Role: "system"}, {Role: "user", Content: "hi"}})
}
