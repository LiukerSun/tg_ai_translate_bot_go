package main

import (
	"bufio"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"tg-bot-go/config"
	"tg-bot-go/handlers"
	"tg-bot-go/logger"
	"tg-bot-go/models"

	"github.com/go-redis/redis/v8"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func main() {
	devMode := flag.Bool("dev", false, "Load local .env.dev")
	flag.Parse()
	logger.Configure()
	if *devMode {
		if err := loadDevEnv(); err != nil {
			log.Fatal("无法加载 .env.dev，请检查文件和格式")
		}
	}

	config.InitConfig()
	config.InitDB()
	if err := models.MigrateWhitelist(config.DB); err != nil {
		log.Fatal("白名单表迁移失败")
	}
	if err := config.InitAdminUser(); err != nil {
		log.Fatal("管理员初始化失败")
	}

	redis.SetLogger(logger.RedisLogger{})
	rdb, err := handlers.InitRedis(config.Config.Redis.Addr)
	if err != nil {
		log.Fatal("Redis 连接失败，请检查配置")
	}
	defer rdb.Close()

	if err := tgbotapi.SetLogger(logger.TelegramLogger{}); err != nil {
		log.Fatal("Telegram 日志初始化失败")
	}
	// Allow time for a full 60-second long poll, while bounding stalled sends.
	client := &http.Client{Timeout: 75 * time.Second}
	bot, err := tgbotapi.NewBotAPIWithClient(config.Config.Telegram.BotToken, tgbotapi.APIEndpoint, client)
	if err != nil {
		log.Fatal("Telegram 初始化失败，请检查令牌和网络")
	}
	if _, err = bot.Request(tgbotapi.DeleteWebhookConfig{}); err != nil {
		log.Fatal("删除 Webhook 失败")
	}
	h := handlers.NewHandler(bot, config.DB, rdb)
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	logger.LogRuntime("Bot started successfully")
	for update := range bot.GetUpdatesChan(u) {
		// Register synchronously so arrival order is preserved within each chat.
		h.Submit(update)
	}
	h.Wait()
}

func loadDevEnv() error {
	file, err := os.Open(".env.dev")
	if err != nil {
		return err
	}
	defer file.Close()
	return readDevEnv(file)
}

func readDevEnv(file io.Reader) error {
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		if err := os.Setenv(strings.TrimSpace(key), strings.Trim(strings.TrimSpace(value), `"'`)); err != nil {
			return err
		}
	}
	return scanner.Err()
}
