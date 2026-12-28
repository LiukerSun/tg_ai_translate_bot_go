package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"tg-bot-go/logger"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const telegramTextLimit = 4096

// telegramTextEnd 按 UTF-16 长度保守分段，返回 UTF-8 字节边界。
func telegramTextEnd(text string) int {
	units := 0
	for i, r := range text {
		units++
		if r > 0xffff {
			units++
		}
		if units > telegramTextLimit {
			return i
		}
	}
	return len(text)
}

func splitTelegramText(text string) []string {
	var parts []string
	visibleEnd := len(strings.TrimRightFunc(text, unicode.IsSpace))
	for visibleEnd > 0 {
		end := telegramTextEnd(text)
		if end < visibleEnd {
			if i := strings.LastIndexByte(text[:end], '\n'); i >= 0 && strings.TrimSpace(text[:i]) != "" {
				end = i + 1
			}
		} else if end < len(text) {
			// 尾部空白溢出时，尽量把最后一个可见字符移到下一段。
			i := strings.LastIndexFunc(text[:end], func(r rune) bool { return !unicode.IsSpace(r) })
			if i > 0 && strings.TrimSpace(text[:i]) != "" && telegramTextEnd(text[i:]) == len(text)-i {
				end = i
			}
		}
		// Telegram 拒绝纯空白消息，无法附到正文的超长空白段直接略过。
		if strings.TrimSpace(text[:end]) != "" {
			parts = append(parts, text[:end])
		}
		text = text[end:]
		visibleEnd -= end
	}
	return parts
}

func (h *Handler) sendText(chatID int64, text string) error {
	return h.sendMessage(tgbotapi.NewMessage(chatID, text))
}

// sendMessage 顺序发送纯文本。失败后立即停止，调用方不能将部分回复记为成功。
func (h *Handler) sendMessage(msg tgbotapi.MessageConfig) error {
	return h.sendMessageContext(context.Background(), msg)
}

func (h *Handler) sendMessageContext(ctx context.Context, msg tgbotapi.MessageConfig) error {
	parts := splitTelegramText(msg.Text)
	if len(parts) == 0 {
		err := errors.New("telegram send: empty text")
		logger.LogRuntime(err.Error())
		return err
	}
	for i, part := range parts {
		// 清空或切换会话后，不再继续发送旧回复的剩余分段。
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := msg
		chunk.Text = part
		if i < len(parts)-1 {
			chunk.ReplyMarkup = nil
		}
		if _, err := h.Bot.Send(chunk); err != nil {
			// 原始错误可能包含带 Bot Token 的 URL 或上游响应。
			reason := "request failed"
			var apiErr *tgbotapi.Error
			if errors.As(err, &apiErr) {
				reason = fmt.Sprintf("status=%d", apiErr.Code)
			}
			sendErr := fmt.Errorf("telegram send part %d/%d: %s", i+1, len(parts), reason)
			logger.LogRuntime(sendErr.Error())
			return sendErr
		}
	}
	return nil
}
