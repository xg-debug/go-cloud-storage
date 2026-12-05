package application

import (
	"context"
	"errors"
	domain "go-cloud-storage/backend/services/user-service/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"log/slog"
	"strings"
	"time"
)

const resetEmailMaxAttempts = 6

func RunResetEmailWorker(ctx context.Context, db *gorm.DB, sender EmailSender, baseURL string) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for i := 0; i < 20; i++ {
			processed, err := ProcessResetEmail(ctx, db, sender, baseURL)
			if err != nil {
				slog.Warn("reset email worker unavailable")
				break
			}
			if !processed {
				break
			}
		}
	}
}

// A one-minute lease is committed before SMTP (whose adapter has a 20-second
// deadline), so no database transaction stays open during network delivery.
func ProcessResetEmail(ctx context.Context, db *gorm.DB, sender EmailSender, baseURL string) (bool, error) {
	var job domain.ResetEmailJob
	var token domain.PasswordResetToken
	var user domain.User
	processed, deliver := false, false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Where("failed = ? AND next_attempt_at <= ?", false, time.Now()).Order("next_attempt_at, id").First(&job).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		processed = true
		err = tx.First(&token, job.TokenID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err != nil || token.Used || !token.ExpiresAt.After(time.Now()) || job.Attempts >= resetEmailMaxAttempts {
			return tx.Model(&job).Update("failed", true).Error
		}
		err = tx.First(&user, token.UserId).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return tx.Model(&job).Update("failed", true).Error
		}
		if err != nil {
			return err
		}
		job.Attempts++
		if err = tx.Model(&job).Updates(map[string]any{"attempts": job.Attempts, "next_attempt_at": time.Now().Add(time.Minute)}).Error; err != nil {
			return err
		}
		deliver = true
		return nil
	})
	if err != nil || !deliver {
		return processed, err
	}
	if ctx.Err() != nil {
		return processed, ctx.Err()
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	err = sender.SendResetPasswordEmail(user.Email, baseURL+"/reset-password?token="+token.Token)
	update := db.WithContext(ctx).Where("id = ? AND attempts = ?", job.ID, job.Attempts)
	if err == nil {
		return true, update.Delete(&domain.ResetEmailJob{}).Error
	}
	// Do not log SMTP errors: server responses can echo recipient or message data.
	failed := job.Attempts >= resetEmailMaxAttempts
	slog.Warn("reset email delivery failed", "jobId", job.ID, "attempt", job.Attempts, "exhausted", failed)
	delay := time.Duration(1<<min(job.Attempts, 8)) * 5 * time.Second
	return true, update.Model(&domain.ResetEmailJob{}).Updates(map[string]any{"failed": failed, "next_attempt_at": time.Now().Add(delay)}).Error
}
