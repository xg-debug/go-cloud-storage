package eventing

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"go-cloud-storage/backend/pkg/platform/persistence"
	ports "go-cloud-storage/backend/pkg/ports"
)

type Outbox struct {
	ID          string `gorm:"primaryKey;size:64"`
	Payload     []byte `gorm:"type:longblob"`
	CreatedAt   time.Time
	DeliveredAt *time.Time `gorm:"index"`
}

func (Outbox) TableName() string { return "event_outbox" }

type Inbox struct {
	ID        string `gorm:"primaryKey;size:64"`
	CreatedAt time.Time
}

func (Inbox) TableName() string { return "event_inbox" }

type Publisher struct{ DB *gorm.DB }

func (*Publisher) Transactional() bool { return true }
func (p *Publisher) Publish(ctx context.Context, event ports.Event) error {
	return Enqueue(persistence.TransactionDB(ctx, p.DB), event)
}
func Enqueue(tx *gorm.DB, event ports.Event) error {
	if event.ID == "" {
		event.ID = uuid.NewString()
	}
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now()
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return tx.Create(&Outbox{ID: event.ID, Payload: data, CreatedAt: time.Now()}).Error
}

// Apply acknowledges duplicate delivery only after the original transaction committed.
func Apply(db *gorm.DB, id string, fn func(*gorm.DB) error) error {
	if id == "" {
		return errors.New("missing event ID")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Inbox{ID: id, CreatedAt: time.Now()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		return fn(tx)
	})
}

// CleanupBatch prunes old delivered Outbox rows and old Inbox rows in bounded batches.
// Undelivered Outbox rows (delivered_at IS NULL) are never removed.
func CleanupBatch(ctx context.Context, db *gorm.DB, cutoff time.Time, batchSize int) (int64, error) {
	if db == nil {
		return 0, nil
	}
	if batchSize <= 0 {
		batchSize = 500
	}
	outboxRes := db.WithContext(ctx).
		Exec("DELETE FROM event_outbox WHERE delivered_at IS NOT NULL AND delivered_at < ? LIMIT ?", cutoff, batchSize)
	if outboxRes.Error != nil {
		return outboxRes.RowsAffected, outboxRes.Error
	}
	inboxRes := db.WithContext(ctx).
		Exec("DELETE FROM event_inbox WHERE created_at < ? LIMIT ?", cutoff, batchSize)
	return outboxRes.RowsAffected + inboxRes.RowsAffected, inboxRes.Error
}

// RunCleanup periodically prunes delivered Outbox and processed Inbox rows older than retention.
func RunCleanup(ctx context.Context, db *gorm.DB, retention, interval time.Duration) {
	if db == nil {
		return
	}
	if retention <= 0 {
		retention = 7 * 24 * time.Hour
	}
	if interval <= 0 {
		interval = time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if deleted, err := CleanupBatch(ctx, db, time.Now().Add(-retention), 500); err != nil && ctx.Err() == nil {
			slog.Warn("outbox/inbox cleanup failed", "error", err)
		} else if deleted > 0 {
			slog.Info("pruned delivered outbox/inbox rows", "count", deleted)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
