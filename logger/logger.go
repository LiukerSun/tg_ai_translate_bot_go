package logger

import (
	"context"
	"io"
	"log"
	"os"

	"gopkg.in/natefinch/lumberjack.v2"
)

// Configure is called once at startup. Tests and library imports never open files.
func Configure() {
	file := &lumberjack.Logger{
		Filename:   "logs/combined.log",
		MaxSize:    10, // MiB
		MaxAge:     7,  // days for rotated files
		MaxBackups: 5,
		Compress:   true,
	}
	log.SetOutput(io.MultiWriter(os.Stdout, file))
}

// LogRuntime accepts operational events only. Never pass payloads, IDs or raw errors.
func LogRuntime(message string) {
	log.Printf("RUNTIME: %s", message)
}

// The clients' default error logs can include request URLs, tokens and payloads.
type TelegramLogger struct{}

func (TelegramLogger) Println(args ...interface{}) {
	// The polling loop reports an error followed by a retry notice.
	if len(args) > 0 {
		if _, ok := args[0].(error); ok {
			LogRuntime("Telegram polling failed; retrying")
		}
	}
}
func (TelegramLogger) Printf(string, ...interface{}) {}

type RedisLogger struct{}

func (RedisLogger) Printf(context.Context, string, ...interface{}) {
	LogRuntime("Redis client warning")
}
