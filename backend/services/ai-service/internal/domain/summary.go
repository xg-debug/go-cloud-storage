package domain

import "time"

type DocumentSummary struct {
	ID          string    `gorm:"primaryKey;size:64"`
	UserID      int       `gorm:"not null;index:idx_ai_summary_user_updated"`
	FileID      string    `gorm:"not null;size:64;uniqueIndex:idx_ai_summary_file_version"`
	FileVersion int64     `gorm:"not null;uniqueIndex:idx_ai_summary_file_version"`
	ContentHash string    `gorm:"size:128"`
	Summary       string    `gorm:"type:text;not null"`
	KeyPoints     string    `gorm:"type:text;not null"`
	Tags          string    `gorm:"type:text"`
	SuggestedName string    `gorm:"size:255;not null;default:''"`
	Model         string    `gorm:"size:255"`
	CreatedAt   time.Time
	UpdatedAt   time.Time `gorm:"index:idx_ai_summary_user_updated"`
}

func (DocumentSummary) TableName() string { return "ai_document_summary" }
