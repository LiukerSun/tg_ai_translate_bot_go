package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"tg-bot-go/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func mockClient(t *testing.T, transport roundTripFunc) {
	t.Helper()
	oldConfig, oldTransport := config.Config.OpenAI, httpClient.Transport
	t.Cleanup(func() {
		config.Config.OpenAI, httpClient.Transport = oldConfig, oldTransport
	})
	config.Config.OpenAI = config.OpenAIConfig{APIKey: "secret", APIURL: "https://example.invalid/api/v1/", Model: "test-model"}
	httpClient.Transport = transport
}

func TestChatEndpoint(t *testing.T) {
	const base = "https://example.invalid/api"
	for _, suffix := range []string{"", "/", "/v1", "/v1/", "/v1/chat/completions"} {
		if got := chatEndpoint(base + suffix); got != base+"/v1/chat/completions" {
			t.Errorf("incorrect endpoint for suffix %q: %s", suffix, got)
		}
	}
}

func TestGetOpenAIResponse(t *testing.T) {
	input := ChatMessage{Role: "user", Content: "你好"}
	mockClient(t, func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.Path != "/api/v1/chat/completions" ||
			req.Header.Get("Authorization") != "Bearer secret" || req.Header.Get("Content-Type") != "application/json" {
			t.Error("incorrect request path, method, or headers")
		}
		var body OpenAIChatRequest
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Model != "test-model" ||
			len(body.Messages) != 1 || body.Messages[0] != input {
			t.Error("unexpected request body")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
			`{"choices":[{"message":{"content":" hello\n"}}]}`))}, nil
	})
	got, err := GetOpenAIResponse([]ChatMessage{input})
	if err != nil || got != " hello\n" {
		t.Fatalf("response should preserve formatting: %q, %v", got, err)
	}
}

func TestProviderFailuresAreRedacted(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		want   string
	}{
		{429, "secret", "HTTP 429"},
		{500, `{"error":{"message":"secret"}}`, "HTTP 500"},
		{200, "secret", "invalid AI response JSON"},
		{200, `{"error":{"message":"secret"}}`, "provider returned an error"},
		{200, `{"choices":[]}`, "empty AI response"},
		{200, `{"choices":[{"message":{"content":" "}}]}`, "empty AI response"},
		{0, "", "transport error"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			mockClient(t, func(*http.Request) (*http.Response, error) {
				if tt.status == 0 {
					return nil, errors.New("secret")
				}
				return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			})
			got, err := GetOpenAIResponse(nil)
			if got != "" || err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "secret") {
				t.Errorf("expected redacted error containing %q, got %v", tt.want, err)
			}
		})
	}
}

func TestRequestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mockClient(t, func(r *http.Request) (*http.Response, error) {
		cancel()
		if !errors.Is(r.Context().Err(), context.Canceled) {
			t.Fatal("request lost caller's context")
		}
		return nil, r.Context().Err()
	})
	if _, err := GetOpenAIResponseContext(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
}
