package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tg-bot-go/config"
	"tg-bot-go/openai"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/alicebob/miniredis/v2"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func chatUpdate(text string) tgbotapi.Update {
	return tgbotapi.Update{Message: &tgbotapi.Message{Chat: &tgbotapi.Chat{ID: 42}, Text: text}}
}

func testChat(t *testing.T, lookups int, ai http.HandlerFunc) (*Handler, *miniredis.Miniredis, *sendRecorder) {
	t.Helper()
	cache := miniredis.RunT(t)
	rdb, err := InitRedis(cache.Addr())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Close() })
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
		conn.Close()
	})
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < lookups; i++ {
		mock.ExpectQuery(`SELECT .* FROM "whitelist_users"`).WillReturnRows(sqlmock.NewRows([]string{"user_id", "is_admin"}).AddRow(42, true))
	}

	server := httptest.NewServer(ai)
	old := config.Config
	config.Config.OpenAI = config.OpenAIConfig{APIURL: server.URL, APIKey: "fake-key", Model: "demo"}
	config.Config.Presets.Items = []config.PresetItem{{Button: "新模式", Command: "/new", Content: "new prompt"}}
	t.Cleanup(func() { server.Close(); config.Config = old })
	client := &sendRecorder{}
	h := NewHandler(client.handler().Bot, db, rdb)
	t.Cleanup(h.Wait)
	return h, cache, client
}

func TestResetDuringTranslation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reset   tgbotapi.Update
		lookups int
	}{
		{"clear", chatUpdate("/clear"), 1},
		{"command", chatUpdate("/new"), 2},
		{"button", tgbotapi.Update{CallbackQuery: &tgbotapi.CallbackQuery{ID: "button-id", Data: "/new", Message: chatUpdate("").Message}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			cancelled := make(chan struct{})
			h, cache, client := testChat(t, tc.lookups, func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				close(started)
				select {
				case <-r.Context().Done():
					close(cancelled)
				case <-time.After(5 * time.Second):
					t.Error("old HTTP request was not cancelled")
				}
			})
			cache.Set(presetKey(42), "old prompt")
			cache.RPush(contextKey(42), "old entry")
			h.Submit(chatUpdate("old request"))
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("AI request did not start")
			}
			h.Submit(chatUpdate("queued old request"))
			h.Submit(tc.reset)
			h.Wait()
			select {
			case <-cancelled:
			case <-time.After(5 * time.Second):
				t.Fatal("upstream did not observe cancellation")
			}
			if cache.Exists(contextKey(42)) {
				t.Fatal("old history restored after reset")
			}
			if tc.name == "clear" {
				if cache.Exists(presetKey(42)) {
					t.Fatal("old preset survived reset")
				}
			} else if preset, _ := cache.Get(presetKey(42)); preset != "new prompt" || cache.TTL(presetKey(42)) != 24*time.Hour {
				t.Fatal("new preset or TTL missing")
			}
			forms := client.forms
			if tc.name == "button" {
				if len(forms) != 2 || forms[0].Get("callback_query_id") != "button-id" {
					t.Fatal("callback not acknowledged")
				}
				forms = forms[1:]
			}
			if len(forms) != 1 || !strings.HasPrefix(forms[0].Get("text"), "已") {
				t.Fatal("unexpected old reply or reset failure")
			}
		})
	}
}

func TestMessageHistoryAndLogs(t *testing.T) {
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	requests := make(chan openai.OpenAIChatRequest, 2)
	h, cache, client := testChat(t, 2, func(w http.ResponseWriter, r *http.Request) {
		var body openai.OpenAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests <- body
		io.WriteString(w, `{"choices":[{"message":{"content":"private-reply"}}]}`)
	})
	h.Submit(chatUpdate("private-request"))
	h.Submit(chatUpdate("second"))
	h.Wait()
	if len(requests) != 2 || len(client.forms) != 2 {
		t.Fatal("expected two completed turns")
	}
	first, second := (<-requests).Messages, (<-requests).Messages
	if len(first) != 2 || len(second) != 4 || second[1].Content != "private-request" || second[2].Content != "private-reply" || second[3].Content != "second" {
		t.Fatalf("wrong request sequence: %v %v", first, second)
	}
	history, _ := cache.List(contextKey(42))
	if len(history) != 4 || cache.TTL(contextKey(42)) != 30*time.Minute {
		t.Fatal("turns or history expiration missing")
	}
	for _, s := range []string{"private-request", "private-reply", "fake-key"} {
		if strings.Contains(logs.String(), s) {
			t.Fatal("sensitive data in logs")
		}
	}
}

func TestFailureDoesNotCommitTurn(t *testing.T) {
	for _, fail := range []string{"model", "telegram"} {
		t.Run(fail, func(t *testing.T) {
			h, cache, client := testChat(t, 1, func(w http.ResponseWriter, r *http.Request) {
				if fail == "model" {
					http.Error(w, "upstream detail", http.StatusServiceUnavailable)
					return
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"`+strings.Repeat("长", 6000)+`"}}]}`)
			})
			cache.RPush(contextKey(42), "original")
			client.failAt = 2
			h.HandleMessage(chatUpdate("request"))
			want := 1
			if fail == "telegram" {
				want = 2
			}
			if len(client.forms) != want {
				t.Fatal("wrong number of sends")
			}
			entries, _ := cache.List(contextKey(42))
			if len(entries) != 1 || entries[0] != "original" {
				t.Fatal("failed delivery changed existing history")
			}
		})
	}
}

func TestHistoryTrimKeepsFullTurns(t *testing.T) {
	h, cache, _ := testChat(t, 0, http.NotFound)
	cache.RPush(contextKey(42), `{"role":"assistant","content":"orphan"}`, `{"role":"user","content":"`+strings.Repeat("大", 3000)+`"}`, `{"role":"assistant","content":"large"}`, `{"role":"user","content":"last"}`, `{"role":"assistant","content":"last reply"}`)
	msgs, err := h.loadMessages(context.Background(), 42, "next")
	if err != nil || len(msgs) != 4 || msgs[1].Content != "last" || msgs[2].Content != "last reply" {
		t.Fatal("expected last complete turn", err)
	}
}

func TestRateLimitAndNonText(t *testing.T) {
	h, cache, client := testChat(t, 0, http.NotFound)
	cache.Set("ratelimit:42", "9")
	h.HandleMessage(chatUpdate(""))
	h.HandleMessage(chatUpdate("/help"))
	if len(client.forms) != 2 || !strings.Contains(client.forms[0].Get("text"), "文字") || !strings.Contains(client.forms[1].Get("text"), "太快") {
		t.Fatal("non-text or rate-limit check failed")
	}
	if cache.TTL("ratelimit:42") != time.Minute {
		t.Fatal("counter should expire")
	}
	cache.Set(presetKey(42), "old")
	h.HandleMessage(chatUpdate("/clear"))
	if cache.Exists(presetKey(42)) {
		t.Fatal("rate limit blocked clear")
	}
}

func TestRedisReadErrorDoesNotSilentlyChangeMode(t *testing.T) {
	h, cache, client := testChat(t, 1, func(w http.ResponseWriter, r *http.Request) {
		t.Error("AI called after failure to load preset")
	})
	// A wrong-type key is different from an absent preset.
	cache.RPush(presetKey(42), "invalid")
	h.HandleMessage(chatUpdate("request"))
	if len(client.forms) != 1 || client.forms[0].Get("text") != cacheFailure || cache.Exists(contextKey(42)) {
		t.Fatal("expected an explicit error without a new turn")
	}
}
