package repository

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	domain "go-cloud-storage/backend/internal/modules/share/domain"
)

// ShareNotificationHook inserts a notification inside the share creation transaction
// and returns an optional after-commit callback for Redis PubSub SSE fanout.
type ShareNotificationHook func(ctx context.Context, tx *gorm.DB, userID int, title, message, link string) (func(), error)

type EventShares struct {
	ShareRepository
	DB       *gorm.DB
	NotifyTx ShareNotificationHook
}

func NewEventShares(db *gorm.DB, notifyTx ShareNotificationHook) *EventShares {
	return &EventShares{ShareRepository: NewShareRepository(db), DB: db, NotifyTx: notifyTx}
}

func (s *EventShares) CreateShareAndEvent(share *domain.Share, name string) (*domain.Share, error) {
	var afterCommit func()
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(share).Error; err != nil {
			return err
		}
		if s.NotifyTx != nil {
			cb, hookErr := s.NotifyTx(context.Background(), tx, share.UserId, "文件分享成功", fmt.Sprintf("文件 %q 已成功创建分享链接", name), "/shared")
			if hookErr != nil {
				return hookErr
			}
			afterCommit = cb
		}
		return nil
	})
	if err == nil && afterCommit != nil {
		afterCommit()
	}
	return share, err
}
