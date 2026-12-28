package handlers

import (
	"context"
	"time"

	"github.com/go-redis/redis/v8"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"gorm.io/gorm"
)

type Handler struct {
	Bot      *tgbotapi.BotAPI
	DB       *gorm.DB
	Redis    *redis.Client
	sessions *sessionQueue
}

func NewHandler(bot *tgbotapi.BotAPI, db *gorm.DB, rdb *redis.Client) *Handler {
	return &Handler{Bot: bot, DB: db, Redis: rdb, sessions: newSessionQueue(10, 100)}
}

// 启动只检查连接。历史、预设和计数由各自的 TTL 管理。
func InitRedis(redisAddr string) (*redis.Client, error) {
	rdb := redis.NewClient(&redis.Options{Addr: redisAddr})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		rdb.Close()
		return nil, err
	}
	return rdb, nil
}
