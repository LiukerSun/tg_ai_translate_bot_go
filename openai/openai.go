package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"tg-bot-go/config"
)

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type OpenAIChatRequest struct {
	Model    string        `json:"model"`
	Messages []ChatMessage `json:"messages"`
}

type OpenAIChatResponse struct {
	Choices []struct {
		Message ChatMessage `json:"message"`
	} `json:"choices"`
	Error *json.RawMessage `json:"error"`
}

var httpClient = &http.Client{
	Timeout: 60 * time.Second,
	// 禁止重定向将对话内容转发至未配置的地址。
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func GetOpenAIResponse(messages []ChatMessage) (string, error) {
	return GetOpenAIResponseContext(context.Background(), messages)
}

func chatEndpoint(base string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return strings.TrimSuffix(base, "/v1") + "/v1/chat/completions"
}

// GetOpenAIResponseContext 允许清空会话或切换预设时取消正在进行的请求。
func GetOpenAIResponseContext(ctx context.Context, messages []ChatMessage) (string, error) {
	cfg := config.Config.OpenAI
	if strings.TrimSpace(cfg.APIKey) == "" || strings.TrimSpace(cfg.Model) == "" || strings.TrimSpace(cfg.APIURL) == "" {
		return "", errors.New("AI configuration is incomplete")
	}

	body, err := json.Marshal(OpenAIChatRequest{Model: cfg.Model, Messages: messages})
	if err != nil {
		return "", errors.New("AI request encoding failed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatEndpoint(cfg.APIURL), bytes.NewReader(body))
	if err != nil {
		return "", errors.New("invalid AI request URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	if cfg.HTTPReferer != "" {
		req.Header.Set("HTTP-Referer", cfg.HTTPReferer)
	}
	if cfg.XTitle != "" {
		req.Header.Set("X-Title", cfg.XTitle)
	}

	// 原始传输错误可能含 URL，上游错误正文可能回显密钥或用户输入。
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", requestError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("AI request failed: HTTP %d", resp.StatusCode)
	}

	const maxResponseBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return "", requestError(ctx, err)
	}
	if len(data) > maxResponseBytes {
		return "", errors.New("AI response too large")
	}
	var result OpenAIChatResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return "", errors.New("invalid AI response JSON")
	}
	if result.Error != nil {
		return "", errors.New("AI provider returned an error")
	}
	if len(result.Choices) == 0 || strings.TrimSpace(result.Choices[0].Message.Content) == "" {
		return "", errors.New("empty AI response")
	}
	return result.Choices[0].Message.Content, nil
}

func requestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return errors.New("AI transport error")
}
