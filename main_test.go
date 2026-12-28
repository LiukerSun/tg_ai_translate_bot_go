package main

import (
	"bytes"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"tg-bot-go/handlers"

	"github.com/alicebob/miniredis/v2"
)

func TestReadDevEnvKeepsValuesOutOfLogs(t *testing.T) {
	const key = "TEST_BOT_DEV_CONFIG_VALUE"
	const value = "dummy-private-value=42"
	t.Setenv(key, "before")
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)

	input := "# example\n\n" + key + " = '" + value + "'\n"
	if err := readDevEnv(strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	if os.Getenv(key) != value {
		t.Error("development value was not loaded verbatim")
	}
	if strings.Contains(logs.String(), "dummy-private-value") {
		t.Error("development value appeared in logs")
	}
}

func TestInitRedisKeepsExistingDataOnReconnect(t *testing.T) {
	server := miniredis.RunT(t)
	values := map[string]string{
		"user:42:preset": "example preset",
		"ratelimit:42":   "3",
		"other:app":      "unrelated",
	}
	for key, value := range values {
		if err := server.Set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	const history = "user:42:context"
	messages := []string{"example request", "example reply"}
	if _, err := server.RPush(history, messages...); err != nil {
		t.Fatal(err)
	}
	server.SetTTL(history, 7*time.Minute)
	server.SetTTL("user:42:preset", 4*time.Hour)
	server.SetTTL("ratelimit:42", 12*time.Second)

	for i := 0; i < 2; i++ {
		client, err := handlers.InitRedis(server.Addr())
		if err != nil {
			t.Fatal(err)
		}
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for key, want := range values {
		if got, err := server.Get(key); err != nil || got != want {
			t.Errorf("reconnecting changed %s", key)
		}
	}
	if got, err := server.List(history); err != nil || !slices.Equal(got, messages) {
		t.Error("reconnecting changed conversation history")
	}
	if server.TTL(history) != 7*time.Minute || server.TTL("user:42:preset") != 4*time.Hour ||
		server.TTL("ratelimit:42") != 12*time.Second {
		t.Error("reconnecting changed key lifetimes")
	}
}
