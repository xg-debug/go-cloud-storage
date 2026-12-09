package repository

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type SummaryRepository struct{ DB *gorm.DB }

func NewSummaryRepository(db *gorm.DB) *SummaryRepository { return &SummaryRepository{DB: db} }

func (r *SummaryRepository) Find(ctx context.Context, userID int, fileID string, fileVersion int64) (*domain.DocumentSummary, error) {
	var summary domain.DocumentSummary
	err := r.DB.WithContext(ctx).
		Where("user_id = ? AND file_id = ? AND file_version = ?", userID, fileID, fileVersion).
		First(&summary).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ports.ErrSummaryNotFound
	}
	return &summary, err
}

func (r *SummaryRepository) Upsert(ctx context.Context, summary *domain.DocumentSummary) error {
	if summary == nil {
		return errors.New("AI document summary is nil")
	}
	now := time.Now()
	if summary.CreatedAt.IsZero() {
		summary.CreatedAt = now
	}
	summary.UpdatedAt = now
	return r.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "file_id"}, {Name: "file_version"}},
		DoUpdates: clause.Assignments(map[string]any{
			"user_id":        summary.UserID,
			"content_hash":   summary.ContentHash,
			"summary":        summary.Summary,
			"key_points":     summary.KeyPoints,
			"tags":           summary.Tags,
			"suggested_name": summary.SuggestedName,
			"model":          summary.Model,
			"updated_at":     now,
		}),
	}).Create(summary).Error
}
