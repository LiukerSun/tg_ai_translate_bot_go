package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func TestSplitTelegramText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		count int
	}{
		{"empty", "", 0},
		{"exact", strings.Repeat("字", 4096), 1},
		{"emoji boundary", strings.Repeat("🙂", 2048), 1},
		{"emoji spill", strings.Repeat("中", 4095) + "🙂尾", 2},
		{"multiple parts", strings.Repeat("a日🙂", 3000), 3},
		{"trailing space", strings.Repeat("英", 4096) + " ", 2},
		{"leading newline", "\n" + strings.Repeat("字", 4096), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := splitTelegramText(tc.text)
			if len(parts) != tc.count || strings.Join(parts, "") != tc.text {
				t.Fatalf("want %d parts with original text, got %d", tc.count, len(parts))
			}
			for _, part := range parts {
				if !utf8.ValidString(part) || len(utf16.Encode([]rune(part))) > 4096 || strings.TrimSpace(part) == "" {
					t.Fatal("invalid, oversized, or blank part")
				}
			}
		})
	}
}

func TestSplitTelegramTextWhitespace(t *testing.T) {
	gap := strings.Repeat(" \t\n", 5000)
	if parts := splitTelegramText(gap); len(parts) != 0 {
		t.Fatal("blank-only message should not be sent")
	}
	parts := splitTelegramText(gap + "one" + gap + "two" + gap)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) != "one" || strings.TrimSpace(parts[1]) != "two" {
		t.Fatal("should skip unrepresentable blank chunks without losing text")
	}
}

type sendRecorder struct {
	forms     []url.Values
	failAt    int
	err       error
	afterSend func()
}

func (c *sendRecorder) Do(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	if err := req.ParseForm(); err != nil {
		return nil, err
	}
	c.forms = append(c.forms, req.PostForm)
	if c.afterSend != nil {
		c.afterSend()
	}
	body := `{"ok":true,"result":{}}`
	if len(c.forms) == c.failAt {
		if c.err != nil {
			return nil, c.err
		}
		body = `{"ok":false,"error_code":429,"description":"private text"}`
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestResetStopsRemainingChunks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &sendRecorder{afterSend: cancel}
	err := c.handler().sendMessageContext(ctx, tgbotapi.NewMessage(42, strings.Repeat("译", 9000)))
	if !errors.Is(err, context.Canceled) || len(c.forms) != 1 {
		t.Fatal("superseded reply sent additional parts")
	}
}

func (c *sendRecorder) handler() *Handler {
	bot := &tgbotapi.BotAPI{Client: c, Token: "test-token"}
	bot.SetAPIEndpoint("https://example.invalid/bot%s/%s")
	return &Handler{Bot: bot}
}

func TestSendMessageBreaksAtNewlineAndKeepsFinalKeyboard(t *testing.T) {
	c := &sendRecorder{}
	first, second := strings.Repeat("一", 3000)+"\n\n", strings.Repeat("二", 2000)
	msg := tgbotapi.NewMessage(123, first+second)
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("帮助", "/help")))
	if err := c.handler().sendMessage(msg); err != nil {
		t.Fatal(err)
	}
	if len(c.forms) != 2 || c.forms[0].Get("text") != first || c.forms[1].Get("text") != second {
		t.Fatal("paragraphs not delivered in order")
	}
	if c.forms[0].Has("reply_markup") || !strings.Contains(c.forms[1].Get("reply_markup"), "/help") {
		t.Fatal("keyboard must accompany only the final part")
	}
}

func TestSendTextErrors(t *testing.T) {
	c := &sendRecorder{}
	h := c.handler()
	if err := h.sendText(123, " \n\t"); err == nil || len(c.forms) != 0 {
		t.Fatal("should reject empty message before sending")
	}
	c.failAt = 2
	err := h.sendText(123, strings.Repeat("a", 9000))
	if len(c.forms) != 2 || err == nil || err.Error() != "telegram send part 2/3: status=429" {
		t.Fatalf("should stop after first failure with sanitized error, got %v", err)
	}
	c = &sendRecorder{failAt: 1, err: errors.New("test-token")}
	err = c.handler().sendText(123, "private text")
	if err == nil || err.Error() != "telegram send part 1/1: request failed" {
		t.Fatal("transport error should be sanitized")
	}
}
