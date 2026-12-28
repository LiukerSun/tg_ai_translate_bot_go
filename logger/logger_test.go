package logger

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestClientLoggersHideRequestData(t *testing.T) {
	var out bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&out)

	const payload = "private-message-example"
	const endpoint = "https://example.invalid/botdummy-token/getUpdates"
	tg := TelegramLogger{}
	tg.Println(errors.New("request failed " + endpoint))
	tg.Println("body", payload)
	tg.Printf("reply: %s", payload)
	RedisLogger{}.Printf(context.Background(), "redis-key-example: %s", payload)

	got := out.String()
	for _, private := range []string{"dummy-token", "example.invalid", payload, "redis-key-example"} {
		if strings.Contains(got, private) {
			t.Error("client log included raw request or response data")
		}
	}
	if !strings.Contains(got, "Telegram") || !strings.Contains(got, "Redis") {
		t.Error("expected a diagnostic for both client failures")
	}
}
