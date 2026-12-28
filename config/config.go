package config

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"tg-bot-go/models"
	"time"

	"github.com/BurntSushi/toml"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	DB     *gorm.DB
	Config Configuration
)

type Configuration struct {
	Database DatabaseConfig
	Telegram TelegramConfig
	OpenAI   OpenAIConfig
	Redis    RedisConfig
	Presets  PresetConfig
	Admin    AdminConfig
}

type DatabaseConfig struct {
	Host     string
	User     string
	Password string
	DBName   string
	Port     string
	SSLMode  string
}

type TelegramConfig struct {
	BotToken string
}

type OpenAIConfig struct {
	Provider    string
	APIURL      string
	APIKey      string
	Model       string
	HTTPReferer string
	XTitle      string
}

type RedisConfig struct {
	Addr string
}

type PresetItem struct {
	Button  string
	Command string
	Content string
}

type PresetConfig struct {
	Items []PresetItem
}

type AdminConfig struct {
	AdminUserIDs []int64 `toml:"admin_user_ids"`
}

func InitConfig() {
	ai, err := loadAIConfig(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}

	// 从环境变量读取配置
	adminIDs := strings.Split(getEnvOrDefault("ADMIN_USER_IDS", ""), ",")
	var adminUserIDs []int64
	for _, idStr := range adminIDs {
		if idStr = strings.TrimSpace(idStr); idStr != "" {
			if id, err := strconv.ParseInt(idStr, 10, 64); err == nil {
				adminUserIDs = append(adminUserIDs, id)
			}
		}
	}

	// 从 TOML 文件读取预设配置
	var presets PresetConfig
	if _, err := toml.DecodeFile("config/presets.toml", &presets); err != nil {
		log.Print("Warning: Could not load config/presets.toml")
		// 使用默认预设
		presets = PresetConfig{
			Items: []PresetItem{},
		}
	}

	Config = Configuration{
		Database: DatabaseConfig{
			Host:     getEnvOrDefault("DB_HOST", "localhost"),
			User:     getEnvOrDefault("DB_USER", "root"),
			Password: getEnvOrDefault("DB_PASSWORD", ""),
			DBName:   getEnvOrDefault("DB_NAME", "tg_bot"),
			Port:     getEnvOrDefault("DB_PORT", "5432"),
			SSLMode:  getEnvOrDefault("DB_SSLMODE", "disable"),
		},
		Telegram: TelegramConfig{
			BotToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
		},
		OpenAI: ai,
		Redis: RedisConfig{
			Addr: fmt.Sprintf("%s:%s",
				getEnvOrDefault("REDIS_HOST", "localhost"),
				getEnvOrDefault("REDIS_PORT", "6379"),
			),
		},
		Presets: presets,
		Admin: AdminConfig{
			AdminUserIDs: adminUserIDs,
		},
	}

	// 验证必要的配置
	validateConfig()
}

// 先确定供应商，再整组读取配置。旧版 .env 可能同时预填两组 URL 和模型。
func loadAIConfig(getenv func(string) string) (OpenAIConfig, error) {
	read := func(name string) string { return strings.TrimSpace(getenv(name)) }
	provider := strings.ToLower(read("AI_PROVIDER"))
	if provider == "" {
		hasOpenAI := read("OPENAI_API_KEY") != ""
		hasOpenRouter := read("OPENROUTER_API_KEY") != ""
		switch {
		case hasOpenAI && hasOpenRouter:
			return OpenAIConfig{}, fmt.Errorf("both API keys are set; specify AI_PROVIDER=openai or openrouter")
		case hasOpenAI:
			provider = "openai"
		case hasOpenRouter:
			provider = "openrouter"
		default:
			return OpenAIConfig{}, fmt.Errorf("set OPENAI_API_KEY or OPENROUTER_API_KEY")
		}
	}

	cfg := OpenAIConfig{Provider: provider}
	switch provider {
	case "openai":
		cfg.APIURL, cfg.Model = "https://api.openai.com", "gpt-4o"
	case "openrouter":
		cfg.APIURL, cfg.Model = "https://openrouter.ai/api", "openai/gpt-4o"
		cfg.HTTPReferer = read("OPENROUTER_HTTP_REFERER")
		cfg.XTitle = read("OPENROUTER_X_TITLE")
	default:
		return OpenAIConfig{}, fmt.Errorf("AI_PROVIDER must be openai or openrouter")
	}

	prefix := strings.ToUpper(provider)
	cfg.APIKey = read(prefix + "_API_KEY")
	if cfg.APIKey == "" {
		return OpenAIConfig{}, fmt.Errorf("%s_API_KEY is required", prefix)
	}
	if model := read(prefix + "_MODEL"); model != "" {
		cfg.Model = model
	}
	if base := read(prefix + "_API_URL"); base != "" {
		cfg.APIURL = strings.TrimRight(base, "/")
	}
	u, err := url.Parse(cfg.APIURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return OpenAIConfig{}, fmt.Errorf("%s_API_URL must be an HTTP(S) base URL without credentials, query or fragment", prefix)
	}
	return cfg, nil
}

func validateConfig() {
	if Config.Database.User == "" {
		log.Fatal("DB_USER is not set")
	}
	if Config.Database.Password == "" {
		log.Fatal("DB_PASSWORD is not set")
	}
	if Config.Database.DBName == "" {
		log.Fatal("DB_NAME is not set")
	}
	if Config.Telegram.BotToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN is not set")
	}
	if len(Config.Admin.AdminUserIDs) == 0 {
		log.Fatal("ADMIN_USER_IDS not set")
	}
}

func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func InitDB() {
	dbConfig := Config.Database
	dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%s sslmode=%s",
		dbConfig.Host, dbConfig.User, dbConfig.Password, dbConfig.DBName, dbConfig.Port, dbConfig.SSLMode)

	var db *gorm.DB
	var err error

	// 增加重试机制 (最多重试 5 次，每次间隔 5 秒)
	for i := 0; i < 5; i++ {
		// 驱动错误与 SQL 可能包含连接配置或用户数据，统一在调用方记录操作结果。
		db, err = gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err == nil {
			break
		}
		if i < 4 {
			log.Printf("连接数据库失败，5秒后重试 (%d/5)", i+1)
			time.Sleep(5 * time.Second)
		}
	}

	if err != nil {
		log.Fatal("无法连接到数据库，请检查配置")
	}
	DB = db
}

func InitAdminUser() error {
	if len(Config.Admin.AdminUserIDs) == 0 {
		return fmt.Errorf("ADMIN_USER_IDS not set")
	}

	// 遍历所有管理员ID
	for _, adminID := range Config.Admin.AdminUserIDs {
		// 检查管理员是否已存在
		var adminUser models.WhitelistUser
		result := DB.Where("user_id = ?", adminID).First(&adminUser)

		switch {
		case result.Error == gorm.ErrRecordNotFound:
			if err := models.AddUserToWhitelist(DB, adminID, true); err != nil {
				return fmt.Errorf("failed to add admin user")
			}
		case result.Error != nil:
			return fmt.Errorf("database error while checking admin user")
		case !adminUser.IsAdmin:
			// 如果用户存在但不是管理员，更新为管理员
			if err := DB.Model(&adminUser).Updates(map[string]interface{}{
				"is_admin":   true,
				"expired_at": time.Now().AddDate(100, 0, 0),
			}).Error; err != nil {
				return fmt.Errorf("failed to update user to admin")
			}
		}
	}
	return nil
}
