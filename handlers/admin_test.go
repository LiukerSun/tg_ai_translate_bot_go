package handlers

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type adminReply struct{ text string }

func (r *adminReply) Do(req *http.Request) (*http.Response, error) {
	r.text = req.FormValue("text")
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{}}`))}, nil
}

// 真实经过命令解析、GORM 和 Telegram SDK，只替换数据库连接与 HTTP 出口。
func adminCommandTest(t *testing.T) (sqlmock.Sqlmock, func(string) string) {
	t.Helper()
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
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(`SELECT .* FROM "whitelist_users" WHERE user_id = .* AND is_admin =`).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "is_admin"}).AddRow(111, true))
	reply := &adminReply{}
	bot := &tgbotapi.BotAPI{Token: "dummy", Client: reply}
	bot.SetAPIEndpoint("https://example.invalid/bot%s/%s")
	h := NewHandler(bot, db, nil)
	return mock, func(command string) string {
		h.handleAdminCommand(tgbotapi.Update{Message: &tgbotapi.Message{
			Chat: &tgbotapi.Chat{ID: 111, Type: "private"}, Text: command,
		}})
		return reply.text
	}
}

type expiryArgument struct{ time.Time }

func (e *expiryArgument) Match(v driver.Value) bool {
	var ok bool
	e.Time, ok = v.(time.Time)
	return ok
}

func TestAddUserExpiryMatchesReply(t *testing.T) {
	for _, tc := range []struct {
		command string
		days    int
	}{{"/adduser 222", 1}, {"/adduser 222 30", 30}} {
		t.Run(tc.command, func(t *testing.T) {
			mock, send := adminCommandTest(t)
			expiry := &expiryArgument{}
			mock.ExpectQuery(`INSERT INTO "whitelist_users"`).
				WithArgs(int64(222), false, expiry).
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
			duration := time.Duration(tc.days) * 24 * time.Hour
			earliest := time.Now().Add(duration)
			reply := send(tc.command)
			latest := time.Now().Add(duration)
			if !strings.Contains(reply, fmt.Sprintf("有效期 %d 天", tc.days)) ||
				expiry.Before(earliest) || expiry.After(latest) {
				t.Fatalf("reply=%q, inserted expiry=%v, expected [%v, %v]", reply, expiry.Time, earliest, latest)
			}
		})
	}
}

func TestAdminRejectInvalidExpiry(t *testing.T) {
	for _, command := range []string{
		"/adduser 222 0", "/adduser 222 -1", "/adduser 222 abc", "/adduser 222 30 extra",
		"/extend 222", "/extend 222 0", "/extend 222 1.5", "/extend 222 99999999999999999999",
		fmt.Sprintf("/adduser 222 %d", maxExpiryDays+1), fmt.Sprintf("/extend 222 %d", maxExpiryDays+1),
	} {
		t.Run(command, func(t *testing.T) {
			_, send := adminCommandTest(t)
			if reply := send(command); !strings.Contains(reply, "格式错误") {
				t.Fatalf("unexpected reply %q", reply)
			}
		})
	}
}

func TestExtendUserExpiry(t *testing.T) {
	for _, tc := range []struct {
		rows int64
		want string
	}{{1, "成功延长用户 222 的有效期 7 天"}, {0, "用户不存在或是管理员"}} {
		t.Run(tc.want, func(t *testing.T) {
			mock, send := adminCommandTest(t)
			mock.ExpectExec(`UPDATE "whitelist_users" SET "expired_at"=GREATEST\(expired_at, .*\) \+ .* \* INTERVAL '1 second' WHERE user_id = .* AND is_admin =`).
				WithArgs(sqlmock.AnyArg(), float64(7*86400), int64(222), false).
				WillReturnResult(sqlmock.NewResult(0, tc.rows))
			if reply := send("/extend 222 7"); !strings.Contains(reply, tc.want) {
				t.Fatalf("unexpected reply %q", reply)
			}
		})
	}
}

func TestAdminDatabaseErrors(t *testing.T) {
	for _, command := range []string{"/adduser 222 7", "/extend 222 7", "/deleteuser 222"} {
		t.Run(command, func(t *testing.T) {
			mock, send := adminCommandTest(t)
			dbErr := errors.New("private database error")
			switch command {
			case "/adduser 222 7":
				mock.ExpectQuery("INSERT INTO").WillReturnError(dbErr)
			case "/extend 222 7":
				mock.ExpectExec("UPDATE").WillReturnError(dbErr)
			case "/deleteuser 222":
				mock.ExpectExec("DELETE").WillReturnError(dbErr)
			}
			if reply := send(command); !strings.Contains(reply, "失败") || strings.Contains(reply, dbErr.Error()) {
				t.Fatalf("unexpected reply %q", reply)
			}
		})
	}
}
