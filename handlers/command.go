package handlers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"tg-bot-go/config"
	"tg-bot-go/logger"

	"github.com/go-redis/redis/v8"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const helpText = "用 /start 选择翻译模式，再发送文字。/clear 清空历史和预设，/expiry 查询有效期，/id 查看聊天 ID。"
const aboutText = "支持多语言翻译和连续对话的 AI 助手。"

func commandOf(text string) string {
	if !strings.HasPrefix(text, "/") {
		return ""
	}
	return strings.Fields(text)[0]
}

func lookupPreset(command string) (config.PresetItem, bool) {
	if command != "" {
		for _, item := range config.Config.Presets.Items {
			if item.Command == command {
				return item, true
			}
		}
	}
	return config.PresetItem{}, false
}

func (h *Handler) sendMenu(chatID int64, text string) {
	var buttons [][]tgbotapi.InlineKeyboardButton
	for _, item := range config.Config.Presets.Items {
		buttons = append(buttons, tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData(item.Button, item.Command)))
	}
	buttons = append(buttons, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("帮助", "/help"),
		tgbotapi.NewInlineKeyboardButtonData("关于", "/about"),
	))
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(buttons...)
	h.sendMessage(msg)
}

func (h *Handler) handleCommand(update tgbotapi.Update) {
	chatID := update.Message.Chat.ID
	command := commandOf(update.Message.Text)
	switch command {
	case "/start":
		h.sendMenu(chatID, "请选择翻译模式。使用 /clear 清空对话并重新选择。")
	case "/help":
		h.sendText(chatID, helpText)
	case "/about":
		h.sendText(chatID, aboutText)
	case "/clear":
		if err := h.Redis.Del(context.Background(), contextKey(chatID), presetKey(chatID)).Err(); err != nil {
			logger.LogRuntime("Redis conversation reset failed")
			h.sendText(chatID, "清空上下文失败，请稍后再试。")
			return
		}
		h.sendMenu(chatID, "已清空所有对话上下文和预设。")
	case "/expiry":
		h.handleExpiryCommand(update)
	case "/id":
		h.sendText(chatID, fmt.Sprintf("当前聊天 ID 是：%d", chatID))
	case "/adduser", "/deleteuser", "/extend", "/checkuser":
		h.handleAdminCommand(update)
	default:
		if preset, ok := lookupPreset(command); ok && h.checkAccess(chatID) {
			h.applyPreset(chatID, preset)
		}
	}
}

func (h *Handler) applyPreset(chatID int64, preset config.PresetItem) {
	ctx := context.Background()
	_, err := h.Redis.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Set(ctx, presetKey(chatID), preset.Content, 24*time.Hour)
		pipe.Del(ctx, contextKey(chatID))
		return nil
	})
	if err != nil {
		logger.LogRuntime("Redis preset change failed")
		h.sendText(chatID, "设置预设失败，请稍后再试。")
		return
	}
	h.sendText(chatID, fmt.Sprintf("已切换到%s，您可以开始对话了。", preset.Button))
}
