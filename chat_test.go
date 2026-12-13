package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const okChatResponse = `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`

func TestRetryableStatus(t *testing.T) {
	for code, want := range map[int]bool{
		200: false,
		400: false,
		401: false,
		404: false,
		429: true,
		500: true,
		502: true,
		503: true,
	} {
		if got := retryableStatus(code); got != want {
			t.Fatalf("retryableStatus(%d) = %v, want %v", code, got, want)
		}
	}
}

func TestPostChatSuccess(t *testing.T) {
	var mu sync.Mutex
	var auth, contentType string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth = r.Header.Get("Authorization")
		contentType = r.Header.Get("Content-Type")
		mu.Unlock()
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	msg, retry, err := postChat(Config{APIKey: "secret"}, server.URL, []byte(`{}`), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if retry {
		t.Fatal("successful request marked retryable")
	}
	if msg.Content != "hello" || msg.FinishReason != "stop" {
		t.Fatalf("unexpected message: %+v", msg)
	}
	mu.Lock()
	defer mu.Unlock()
	if auth != "Bearer secret" {
		t.Fatalf("Authorization = %q", auth)
	}
	if contentType != "application/json" {
		t.Fatalf("Content-Type = %q", contentType)
	}
}

func TestPostChatHTTPStatus(t *testing.T) {
	tests := []struct {
		code  int
		retry bool
	}{
		{400, false},
		{429, true},
		{500, true},
		{503, true},
	}
	for _, tc := range tests {
		t.Run(http.StatusText(tc.code), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
				io.WriteString(w, "nope")
			}))
			defer server.Close()

			_, retry, err := postChat(Config{}, server.URL, []byte(`{}`), time.Second)
			if err == nil {
				t.Fatal("expected an error")
			}
			if retry != tc.retry {
				t.Fatalf("retry = %v, want %v", retry, tc.retry)
			}
			if !strings.Contains(err.Error(), "HTTP") {
				t.Fatalf("error %q does not mention the status", err)
			}
		})
	}
}

func TestPostChatPayloadErrors(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"invalid json", "not json", "unreadable response"},
		{"api error", `{"error":{"message":"boom"}}`, "api error: boom"},
		{"no choices", `{}`, "no choices"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, tc.body)
			}))
			defer server.Close()

			_, retry, err := postChat(Config{}, server.URL, []byte(`{}`), time.Second)
			if err == nil {
				t.Fatal("expected an error")
			}
			if retry {
				t.Fatal("payload error marked retryable")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

func TestChatRetriesOnRateLimit(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, "slow down")
			return
		}
		io.WriteString(w, okChatResponse)
	}))
	defer server.Close()

	msg, err := chat(Config{BaseURL: server.URL, Model: "test"}, []Message{{Role: "user", Content: "hi"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("made %d requests, want 2", got)
	}
	if msg.Content != "ok" {
		t.Fatalf("content = %q", msg.Content)
	}
}

func TestChatDoesNotRetryClientError(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, "bad request")
	}))
	defer server.Close()

	if _, err := chat(Config{BaseURL: server.URL, Model: "test"}, []Message{{Role: "user", Content: "hi"}}, nil); err == nil {
		t.Fatal("expected an error")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("made %d requests, want 1", got)
	}
}

func TestChatTrimsHistoryInPayload(t *testing.T) {
	var mu sync.Mutex
	var received []Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		mu.Lock()
		received = payload.Messages
		mu.Unlock()
		io.WriteString(w, okChatResponse)
	}))
	defer server.Close()

	messages := []Message{
		{Role: "system", Content: "s"},
		{Role: "user", Content: strings.Repeat("a", 1000)},
		{Role: "assistant", Content: "old"},
		{Role: "user", Content: "new"},
		{Role: "assistant", Content: "reply"},
	}
	cfg := Config{BaseURL: server.URL, Model: "test", MaxHistoryChars: 100}
	if _, err := chat(cfg, messages, nil); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 3 {
		t.Fatalf("sent %d messages, want 3: %+v", len(received), received)
	}
	if received[0].Role != "system" || received[1].Content != "new" {
		t.Fatalf("unexpected payload: %+v", received)
	}
	if len(messages) != 5 {
		t.Fatal("chat mutated the caller's history")
	}
}
