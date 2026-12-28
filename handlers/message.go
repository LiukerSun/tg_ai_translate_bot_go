package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"tg-bot-go/logger"
	"tg-bot-go/models"
	"tg-bot-go/openai"

	"github.com/go-redis/redis/v8"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const maxContextRunes = 3000
const cacheFailure = "暂时无法读取会话，请稍后再试。"

func contextKey(id int64) string { return fmt.Sprintf("user:%d:context", id) }
func presetKey(id int64) string  { return fmt.Sprintf("user:%d:preset", id) }

func (h *Handler) checkAccess(id int64) bool {
	valid, err := models.IsUserValid(h.DB, id)
	if err != nil {
		logger.LogRuntime("Whitelist lookup failed")
		h.sendText(id, "系统错误，请稍后再试。")
		return false
	}
	if !valid {
		h.sendText(id, "您的使用权限已过期或未获得授权。")
	}
	return valid
}

func (h *Handler) handleMessage(ctx context.Context, update tgbotapi.Update) {
	id := update.Message.Chat.ID
	text := update.Message.Text
	cmd := commandOf(text)
	if cmd == "" && ctx.Err() != nil {
		return
	}

	// A reset must always be able to discard old state, even at the rate limit.
	if cmd == "/clear" {
		h.handleCommand(update)
		return
	}
	count, err := rateCounter.Run(context.Background(), h.Redis, []string{fmt.Sprintf("ratelimit:%d", id)}).Int64()
	if err != nil {
		logger.LogRuntime("Redis rate counter failed")
		h.sendText(id, cacheFailure)
		return
	}
	if count > 10 {
		h.sendText(id, "您发送消息太快了，请稍后再试。")
		return
	}
	if cmd != "" {
		h.handleCommand(update)
		return
	}
	if strings.TrimSpace(text) == "" {
		h.sendText(id, "请发送需要翻译的文字。")
		return
	}
	if !h.checkAccess(id) {
		return
	}
	messages, err := h.loadMessages(ctx, id, text)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		logger.LogRuntime("Redis conversation read failed")
		h.sendText(id, cacheFailure)
		return
	}

	start := time.Now()
	response, err := openai.GetOpenAIResponseContext(ctx, messages)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		// The AI client exposes only a category and optional HTTP status.
		logger.LogRuntime(fmt.Sprintf("AI request failed after %d ms: %s", time.Since(start).Milliseconds(), err))
		h.sendText(id, "获取响应失败，请稍后再试。")
		return
	}
	logger.LogRuntime(fmt.Sprintf("AI request completed in %d ms", time.Since(start).Milliseconds()))
	if err := h.sendMessageContext(ctx, tgbotapi.NewMessage(id, response)); err != nil || ctx.Err() != nil {
		return // Never record an undelivered or superseded reply.
	}
	if err := h.saveTurn(ctx, id, messages, response); err != nil && ctx.Err() == nil {
		logger.LogRuntime("Redis conversation save failed")
		h.sendText(id, "本轮对话未能保存，下一条消息可能缺少上下文。")
	}
}

// Increment and expire together. Also repair an old counter left without a TTL.
var rateCounter = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
if redis.call('TTL', KEYS[1]) < 0 then
  redis.call('EXPIRE', KEYS[1], 60)
end
return count
`)

func (h *Handler) loadMessages(ctx context.Context, id int64, text string) ([]openai.ChatMessage, error) {
	preset, err := h.Redis.Get(ctx, presetKey(id)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	if preset == "" {
		preset = "你是一个有帮助的助手。"
	}
	raw, err := h.Redis.LRange(ctx, contextKey(id), -maxContextRunes, -1).Result()
	if err != nil {
		return nil, err
	}
	budget := maxContextRunes - utf8.RuneCountInString(preset) - utf8.RuneCountInString(text)
	// Keep a suffix of complete turns. Old versions sometimes left an orphan
	// assistant message at the front. Never trim the real list before delivery.
	history := make([]openai.ChatMessage, len(raw))
	start := len(raw)
	for start >= 2 && budget > 0 {
		user, reply := &history[start-2], &history[start-1]
		if json.Unmarshal([]byte(raw[start-2]), user) != nil || user.Role != "user" ||
			json.Unmarshal([]byte(raw[start-1]), reply) != nil || reply.Role != "assistant" {
			break
		}
		budget -= utf8.RuneCountInString(user.Content) + utf8.RuneCountInString(reply.Content)
		if budget < 0 {
			break
		}
		start -= 2
	}
	messages := []openai.ChatMessage{{Role: "system", Content: preset}}
	messages = append(messages, history[start:]...)
	return append(messages, openai.ChatMessage{Role: "user", Content: text}), nil
}

func (h *Handler) saveTurn(ctx context.Context, id int64, messages []openai.ChatMessage, response string) error {
	key := contextKey(id)
	user, err := json.Marshal(messages[len(messages)-1])
	if err != nil {
		return err
	}
	reply, err := json.Marshal(openai.ChatMessage{Role: "assistant", Content: response})
	if err != nil {
		return err
	}
	keep := int64(len(messages) - 2)
	_, err = h.Redis.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		if keep > 0 {
			pipe.LTrim(ctx, key, -keep, -1)
		} else {
			pipe.Del(ctx, key)
		}
		pipe.RPush(ctx, key, user, reply)
		pipe.Expire(ctx, key, 30*time.Minute)
		return nil
	})
	return err
}
