package handlers

import (
	"tg-bot-go/logger"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func (h *Handler) handleCallback(update tgbotapi.Update) {
	cb := update.CallbackQuery
	chatID := cb.Message.Chat.ID
	// Telegram clients show a spinner until this acknowledgement arrives.
	if _, err := h.Bot.Request(tgbotapi.NewCallback(cb.ID, "")); err != nil {
		logger.LogRuntime("Telegram callback acknowledgement failed")
	}
	switch cb.Data {
	case "/help":
		h.sendText(chatID, helpText)
	case "/about":
		h.sendText(chatID, aboutText)
	default:
		if preset, ok := lookupPreset(cb.Data); ok && h.checkAccess(chatID) {
			h.applyPreset(chatID, preset)
		}
	}
}
