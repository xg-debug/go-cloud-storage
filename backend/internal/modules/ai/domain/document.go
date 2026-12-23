package domain

import "time"

type IndexStatus string

const (
	IndexPending     IndexStatus = "pending"
	IndexParsing     IndexStatus = "parsing"
	IndexIndexing    IndexStatus = "indexing"
	IndexReady       IndexStatus = "ready"
	IndexFailed      IndexStatus = "failed"
	IndexUnsupported IndexStatus = "unsupported"
	IndexDeleting    IndexStatus = "deleting"
	IndexDeleted     IndexStatus = "deleted"
)

var allowedTransitions = map[IndexStatus]map[IndexStatus]bool{
	IndexPending:     {IndexParsing: true, IndexFailed: true, IndexDeleting: true, IndexDeleted: true},
	IndexParsing:     {IndexPending: true, IndexIndexing: true, IndexFailed: true, IndexUnsupported: true, IndexDeleting: true, IndexDeleted: true},
	IndexIndexing:    {IndexPending: true, IndexReady: true, IndexFailed: true, IndexDeleting: true, IndexDeleted: true},
	IndexReady:       {IndexPending: true, IndexDeleting: true, IndexDeleted: true},
	IndexFailed:      {IndexPending: true, IndexDeleting: true, IndexDeleted: true},
	IndexUnsupported: {IndexPending: true, IndexDeleting: true, IndexDeleted: true},
	IndexDeleting:    {IndexFailed: true, IndexDeleted: true},
	IndexDeleted:     {IndexPending: true},
}

func (s IndexStatus) Valid() bool {
	_, ok := allowedTransitions[s]
	return ok
}

func (s IndexStatus) CanTransitionTo(next IndexStatus) bool {
	return s == next || allowedTransitions[s][next]
}

type Document struct {
	ID             string      `gorm:"primaryKey;size:64"`
	UserID         int         `gorm:"not null;index:idx_ai_document_user_updated"`
	FileID         string      `gorm:"not null;size:64;uniqueIndex:idx_ai_document_file_version"`
	FileVersion    int64       `gorm:"not null;uniqueIndex:idx_ai_document_file_version"`
	ObjectKey      string      `gorm:"not null;size:1024"`
	ContentHash    string      `gorm:"size:128"`
	MIMEType       string      `gorm:"size:255"`
	Status         IndexStatus `gorm:"not null;size:32;index:idx_ai_document_status_retry"`
	ChunkCount     int         `gorm:"not null;default:0"`
	ParserVersion  string      `gorm:"size:128"`
	EmbeddingModel string      `gorm:"size:255"`
	LastErrorCode  string      `gorm:"size:128"`
	Attempts       int         `gorm:"not null;default:0"`
	LeaseToken     string      `gorm:"size:64"`
	NextAttemptAt  *time.Time  `gorm:"index:idx_ai_document_status_retry"`
	IndexedAt      *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time `gorm:"index:idx_ai_document_user_updated"`
}

func (Document) TableName() string { return "ai_document" }
