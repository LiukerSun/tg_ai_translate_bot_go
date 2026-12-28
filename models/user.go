package models

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

type WhitelistUser struct {
	ID        uint      `gorm:"primaryKey"`
	UserID    int64     `gorm:"uniqueIndex"`
	IsAdmin   bool      `gorm:"default:false"`
	ExpiredAt time.Time `gorm:"not null"`
}

// 自动迁移
func MigrateWhitelist(db *gorm.DB) error {
	return db.AutoMigrate(&WhitelistUser{})
}

// AddUserToWhitelist 默认授予普通用户一天使用权，管理员不受有效期限制。
func AddUserToWhitelist(db *gorm.DB, userID int64, isAdmin bool) error {
	if !isAdmin {
		return AddUserForDuration(db, userID, 24*time.Hour)
	}
	return db.Create(&WhitelistUser{
		UserID:    userID,
		IsAdmin:   true,
		ExpiredAt: time.Now().AddDate(100, 0, 0),
	}).Error
}

var errInvalidDuration = errors.New("有效期必须大于零")

// AddUserForDuration 使用命令指定的有效期创建普通用户。
func AddUserForDuration(db *gorm.DB, userID int64, duration time.Duration) error {
	if duration <= 0 {
		return errInvalidDuration
	}
	return db.Create(&WhitelistUser{
		UserID:    userID,
		ExpiredAt: time.Now().Add(duration),
	}).Error
}

// DeleteUserFromWhitelist 只允许删除普通用户。
func DeleteUserFromWhitelist(db *gorm.DB, userID int64) error {
	result := db.Where("user_id = ? AND is_admin = ?", userID, false).Delete(&WhitelistUser{})
	if result.Error == nil && result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

// 检查用户是否有效
func IsUserValid(db *gorm.DB, userID int64) (bool, error) {
	var user WhitelistUser
	if err := db.Where("user_id = ?", userID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}

	// 管理员永久有效
	if user.IsAdmin {
		return true, nil
	}

	// 检查是否过期
	return time.Now().Before(user.ExpiredAt), nil
}

// ExtendUserExpiry 用一条 PostgreSQL 更新语句续期，避免多位管理员同时操作时覆盖彼此的结果。
func ExtendUserExpiry(db *gorm.DB, userID int64, duration time.Duration) error {
	if duration <= 0 {
		return errInvalidDuration
	}
	// 已过期的从当前时间开始，未过期的从原到期时间开始。按秒计算，保持每天 24 小时。
	result := db.Model(&WhitelistUser{}).
		Where("user_id = ? AND is_admin = ?", userID, false).
		Update("expired_at", gorm.Expr("GREATEST(expired_at, ?) + ? * INTERVAL '1 second'", time.Now(), duration.Seconds()))
	if result.Error == nil && result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

// 获取用户有效期信息
func GetUserExpiry(db *gorm.DB, userID int64) (*WhitelistUser, error) {
	var user WhitelistUser
	if err := db.Where("user_id = ?", userID).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}
