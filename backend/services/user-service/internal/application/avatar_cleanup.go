package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-cloud-storage/backend/pkg/ports"
	domain "go-cloud-storage/backend/services/user-service/internal/domain"
)

// Only keys in this user's avatar namespace can be queued. External default
// avatars and other users' keys are never deletion targets.
func ownedAvatarKey(value string, userID int) string {
	u, err := url.Parse(value)
	if err != nil {
		return ""
	}
	key := u.Path
	if i := strings.Index(key, "/avatars/"); i >= 0 {
		key = key[i+1:]
	}
	prefix := fmt.Sprintf("avatars/%d", userID)
	if !strings.HasPrefix(key, prefix+"/") && !strings.HasPrefix(key, prefix+".") {
		return ""
	}
	if strings.Contains(key, "..") {
		return ""
	}
	return key
}

func RunAvatarCleanup(ctx context.Context, db *gorm.DB, storage ports.Storage) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for i := 0; i < 20; i++ {
			done, err := ProcessAvatarDeletion(ctx, db, storage)
			if err != nil {
				slog.Warn("avatar cleanup failed", "error", err)
				break
			}
			if !done {
				break
			}
		}
	}
}

func ProcessAvatarDeletion(ctx context.Context, db *gorm.DB, storage ports.Storage) (bool, error) {
	processed := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var job domain.AvatarDeletion
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("next_attempt_at <= ?", time.Now()).Order("next_attempt_at, id").First(&job).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		processed = true
		var user domain.User
		err = tx.First(&user, job.UserID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if ownedAvatarKey(job.ObjectKey, job.UserID) != job.ObjectKey {
			return fmt.Errorf("invalid queued avatar key")
		}
		if ownedAvatarKey(user.Avatar, job.UserID) == job.ObjectKey {
			return tx.Delete(&job).Error
		}
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = storage.DeleteFile(callCtx, job.ObjectKey)
		cancel()
		if err != nil {
			return tx.Model(&job).Updates(map[string]any{"attempts": job.Attempts + 1, "next_attempt_at": time.Now().Add(time.Second * time.Duration(1<<min(job.Attempts+1, 8)))}).Error
		}
		return tx.Delete(&job).Error
	})
	return processed, err
}
