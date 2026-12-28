package handlers

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"tg-bot-go/models"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"gorm.io/gorm"
)

const (
	maxExpiryDays   = int64(math.MaxInt64 / (24 * time.Hour))
	userQueryFailed = "查询用户信息失败，请稍后再试。"
)

// handleAdminCommand 管理员命令处理函数
func (h *Handler) handleAdminCommand(update tgbotapi.Update) {
	chatID := update.Message.Chat.ID
	text := update.Message.Text

	// 检查发送者是否是管理员
	var admin models.WhitelistUser
	if err := h.DB.Where("user_id = ? AND is_admin = ?", chatID, true).First(&admin).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			h.sendText(chatID, "您没有管理员权限。")
		} else {
			h.sendText(chatID, userQueryFailed)
		}
		return
	}

	// 解析命令
	parts := strings.Fields(text)
	if len(parts) == 0 {
		return
	}
	command := parts[0]

	// 处理不需要参数的命令
	if command == "/checkuser" && len(parts) == 1 {
		var users []models.WhitelistUser
		if err := h.DB.Order("user_id").Find(&users).Error; err != nil {
			h.sendText(chatID, "获取用户列表失败。")
			return
		}

		var messageText strings.Builder
		messageText.WriteString("当前用户列表：\n\n")
		for _, user := range users {
			if user.IsAdmin {
				messageText.WriteString(fmt.Sprintf("用户 ID: %d (管理员)\n", user.UserID))
			} else {
				remainingTime := user.ExpiredAt.Sub(time.Now())
				if remainingTime <= 0 {
					messageText.WriteString(fmt.Sprintf("用户 ID: %d (已过期)\n", user.UserID))
				} else {
					days := int(remainingTime.Hours() / 24)
					hours := int(remainingTime.Hours()) % 24
					messageText.WriteString(fmt.Sprintf("用户 ID: %d (剩余 %d 天 %d 小时)\n", user.UserID, days, hours))
				}
			}
		}
		messageText.WriteString("\n使用 /checkuser <用户ID> 查看指定用户详细信息")

		h.sendText(chatID, messageText.String())
		return
	}

	if len(parts) < 2 || len(parts) > 3 ||
		(command == "/extend" && len(parts) != 3) ||
		((command == "/deleteuser" || command == "/checkuser") && len(parts) != 2) {
		h.sendText(chatID, "格式错误。正确格式：\n/adduser <用户ID> [天数]\n/deleteuser <用户ID>\n/extend <用户ID> <天数>\n/checkuser [用户ID]")
		return
	}

	userID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || userID == 0 {
		h.sendText(chatID, "用户ID格式错误。")
		return
	}

	// 只有 /adduser 省略天数时使用默认值。先检查范围再相乘，避免 time.Duration 溢出。
	days := int64(1)
	if len(parts) == 3 {
		days, err = strconv.ParseInt(parts[2], 10, 64)
		if err != nil || days < 1 || days > maxExpiryDays {
			h.sendText(chatID, fmt.Sprintf("天数格式错误，请输入 1 至 %d 之间的整数。", maxExpiryDays))
			return
		}
	}

	switch command {
	case "/checkuser":
		user, err := models.GetUserExpiry(h.DB, userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				h.sendText(chatID, fmt.Sprintf("用户 %d 不存在。", userID))
			} else {
				h.sendText(chatID, userQueryFailed)
			}
			return
		}

		var messageText string
		if user.IsAdmin {
			messageText = fmt.Sprintf("用户 %d 是管理员用户，永久有效。", userID)
		} else {
			remainingTime := user.ExpiredAt.Sub(time.Now())
			if remainingTime <= 0 {
				messageText = fmt.Sprintf("用户 %d 的使用权限已过期。\n过期时间：%v", userID, user.ExpiredAt.Format("2006-01-02 15:04:05"))
			} else {
				days := int(remainingTime.Hours() / 24)
				hours := int(remainingTime.Hours()) % 24
				messageText = fmt.Sprintf("用户 %d 的使用权限还剩 %d 天 %d 小时。\n到期时间：%v",
					userID, days, hours, user.ExpiredAt.Format("2006-01-02 15:04:05"))
			}
		}
		h.sendText(chatID, messageText)

	case "/adduser":
		if err := models.AddUserForDuration(h.DB, userID, time.Duration(days)*24*time.Hour); err != nil {
			h.sendText(chatID, "添加用户失败，请检查用户是否已存在或稍后再试。")
			return
		}
		h.sendText(chatID, fmt.Sprintf("成功添加用户 %d 到白名单，有效期 %d 天。", userID, days))

	case "/deleteuser":
		if err := models.DeleteUserFromWhitelist(h.DB, userID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				h.sendText(chatID, "用户不存在或是管理员。")
			} else {
				h.sendText(chatID, "删除用户失败，请稍后再试。")
			}
			return
		}
		h.sendText(chatID, fmt.Sprintf("成功从白名单中删除用户 %d。", userID))

	case "/extend":
		if err := models.ExtendUserExpiry(h.DB, userID, time.Duration(days)*24*time.Hour); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				h.sendText(chatID, "用户不存在或是管理员。")
			} else {
				h.sendText(chatID, "延长用户有效期失败，请稍后再试。")
			}
			return
		}
		h.sendText(chatID, fmt.Sprintf("成功延长用户 %d 的有效期 %d 天。", userID, days))
	}
}

// handleExpiryCommand 处理有效期查询
func (h *Handler) handleExpiryCommand(update tgbotapi.Update) {
	chatID := update.Message.Chat.ID

	user, err := models.GetUserExpiry(h.DB, chatID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			h.sendText(chatID, "您还不是白名单用户。")
		} else {
			h.sendText(chatID, userQueryFailed)
		}
		return
	}

	var messageText string
	if user.IsAdmin {
		messageText = "您是管理员用户，永久有效。"
	} else {
		remainingTime := user.ExpiredAt.Sub(time.Now())
		if remainingTime <= 0 {
			messageText = "您的使用权限已过期。"
		} else {
			days := int(remainingTime.Hours() / 24)
			hours := int(remainingTime.Hours()) % 24
			messageText = fmt.Sprintf("您的使用权限还剩 %d 天 %d 小时。", days, hours)
		}
	}

	h.sendText(chatID, messageText)
}
