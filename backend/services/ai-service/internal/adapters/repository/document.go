package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

var (
	ErrNotFound = ports.ErrDocumentNotFound
	ErrBusy     = ports.ErrIndexBusy
	ErrNoWork   = ports.ErrNoIndexWork
)

type DocumentRepository struct{ DB *gorm.DB }

func NewDocumentRepository(db *gorm.DB) *DocumentRepository { return &DocumentRepository{DB: db} }

func (r *DocumentRepository) Find(ctx context.Context, userID int, fileID string, fileVersion int64) (*domain.Document, error) {
	var document domain.Document
	err := r.DB.WithContext(ctx).Where("user_id = ? AND file_id = ? AND file_version = ?", userID, fileID, fileVersion).First(&document).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &document, err
}

func (r *DocumentRepository) Latest(ctx context.Context, userID int, fileID string) (*domain.Document, error) {
	var document domain.Document
	err := r.DB.WithContext(ctx).Where("user_id = ? AND file_id = ?", userID, fileID).Order("file_version DESC").First(&document).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &document, err
}

func (r *DocumentRepository) LatestByFileIDs(ctx context.Context, userID int, fileIDs []string) (map[string]domain.Document, error) {
	result := make(map[string]domain.Document, len(fileIDs))
	if userID <= 0 || len(fileIDs) == 0 {
		return result, nil
	}
	var documents []domain.Document
	err := r.DB.WithContext(ctx).
		Where("user_id = ? AND file_id IN ?", userID, fileIDs).
		Order("file_id ASC, file_version DESC").
		Find(&documents).Error
	if err != nil {
		return nil, err
	}
	for _, doc := range documents {
		if _, exists := result[doc.FileID]; !exists {
			result[doc.FileID] = doc
		}
	}
	return result, nil
}

func (r *DocumentRepository) Save(ctx context.Context, document *domain.Document) error {
	return r.DB.WithContext(ctx).Save(document).Error
}

func (r *DocumentRepository) Queue(ctx context.Context, document *domain.Document) error {
	return r.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return Queue(tx, document) })
}

func Queue(tx *gorm.DB, document *domain.Document) error {
	if document == nil {
		return errors.New("AI document is nil")
	}
	var existing domain.Document
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("file_id = ? AND file_version = ?", document.FileID, document.FileVersion).First(&existing).Error
	if err == nil && (existing.Status == domain.IndexParsing || existing.Status == domain.IndexIndexing) {
		return ErrBusy
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	now := time.Now()
	document.Status = domain.IndexPending
	document.Attempts = 0
	document.LeaseToken = ""
	document.LastErrorCode = ""
	document.NextAttemptAt = &now
	document.IndexedAt = nil
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "file_id"}, {Name: "file_version"}},
		DoUpdates: clause.Assignments(map[string]any{
			"user_id": document.UserID, "object_key": document.ObjectKey, "content_hash": document.ContentHash,
			"mime_type": document.MIMEType, "status": document.Status, "chunk_count": 0,
			"last_error_code": "", "attempts": 0, "lease_token": "", "next_attempt_at": now, "indexed_at": nil, "updated_at": now,
		}),
	}).Create(document).Error
}

func (r *DocumentRepository) Acquire(ctx context.Context, lease time.Duration) (*domain.Document, error) {
	if lease <= 0 {
		return nil, errors.New("AI document lease must be positive")
	}
	var document domain.Document
	now := time.Now()
	err := r.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("(status IN ? AND (next_attempt_at IS NULL OR next_attempt_at <= ?)) OR (status IN ? AND next_attempt_at <= ?)",
				[]domain.IndexStatus{domain.IndexPending, domain.IndexDeleting}, now, []domain.IndexStatus{domain.IndexParsing, domain.IndexIndexing}, now).
			Order("next_attempt_at ASC, updated_at ASC").First(&document)
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return ErrNoWork
		}
		if result.Error != nil {
			return result.Error
		}
		leaseUntil := now.Add(lease)
		leaseToken := uuid.NewString()
		nextStatus := domain.IndexParsing
		if document.Status == domain.IndexDeleting {
			nextStatus = domain.IndexDeleting
		}
		result = tx.Model(&domain.Document{}).Where("id = ? AND status = ?", document.ID, document.Status).
			Updates(map[string]any{"status": nextStatus, "attempts": gorm.Expr("attempts + 1"), "lease_token": leaseToken, "next_attempt_at": leaseUntil, "last_error_code": ""})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrNoWork
		}
		document.Status = nextStatus
		document.Attempts++
		document.LeaseToken = leaseToken
		document.NextAttemptAt = &leaseUntil
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &document, nil
}

func (r *DocumentRepository) MarkIndexing(ctx context.Context, document *domain.Document, lease time.Duration, parserVersion, embeddingModel string) error {
	if document == nil || lease <= 0 || !document.Status.CanTransitionTo(domain.IndexIndexing) {
		return errors.New("invalid AI indexing transition")
	}
	leaseUntil := time.Now().Add(lease)
	result := r.DB.WithContext(ctx).Model(&domain.Document{}).Where("id = ? AND status = ? AND lease_token = ?", document.ID, document.Status, document.LeaseToken).
		Updates(map[string]any{"status": domain.IndexIndexing, "next_attempt_at": leaseUntil, "parser_version": parserVersion, "embedding_model": embeddingModel})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNotFound
	}
	document.Status = domain.IndexIndexing
	document.NextAttemptAt = &leaseUntil
	return nil
}

func (r *DocumentRepository) Complete(ctx context.Context, document *domain.Document, chunks int) error {
	if document == nil || chunks < 1 || !document.Status.CanTransitionTo(domain.IndexReady) {
		return errors.New("invalid AI completion transition")
	}
	now := time.Now()
	result := r.DB.WithContext(ctx).Model(&domain.Document{}).Where("id = ? AND status = ? AND lease_token = ?", document.ID, document.Status, document.LeaseToken).
		Updates(map[string]any{"status": domain.IndexReady, "chunk_count": chunks, "lease_token": "", "next_attempt_at": nil, "last_error_code": "", "indexed_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNotFound
	}
	document.Status = domain.IndexReady
	document.ChunkCount = chunks
	document.NextAttemptAt = nil
	document.LeaseToken = ""
	document.IndexedAt = &now
	return nil
}

func (r *DocumentRepository) CompleteDeletion(ctx context.Context, document *domain.Document) error {
	if document == nil || document.Status != domain.IndexDeleting || document.LeaseToken == "" {
		return errors.New("invalid AI deletion completion")
	}
	result := r.DB.WithContext(ctx).Model(&domain.Document{}).
		Where("id = ? AND status = ? AND lease_token = ?", document.ID, domain.IndexDeleting, document.LeaseToken).
		Updates(map[string]any{"status": domain.IndexDeleted, "chunk_count": 0, "lease_token": "", "next_attempt_at": nil, "last_error_code": "", "indexed_at": nil})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNotFound
	}
	document.Status = domain.IndexDeleted
	document.ChunkCount = 0
	document.LeaseToken = ""
	document.NextAttemptAt = nil
	document.IndexedAt = nil
	return nil
}

func (r *DocumentRepository) Fail(ctx context.Context, document *domain.Document, code string, maxAttempts int, permanent bool) error {
	if document == nil || code == "" || maxAttempts < 1 || (document.Status != domain.IndexParsing && document.Status != domain.IndexIndexing && document.Status != domain.IndexDeleting) {
		return errors.New("invalid AI failure transition")
	}
	status := domain.IndexPending
	if document.Status == domain.IndexDeleting {
		status = domain.IndexDeleting
	}
	var next *time.Time
	if permanent || document.Attempts >= maxAttempts {
		status = domain.IndexFailed
	} else {
		delay := time.Second * time.Duration(1<<min(document.Attempts-1, 9))
		value := time.Now().Add(delay)
		next = &value
	}
	result := r.DB.WithContext(ctx).Model(&domain.Document{}).Where("id = ? AND status = ? AND lease_token = ?", document.ID, document.Status, document.LeaseToken).
		Updates(map[string]any{"status": status, "lease_token": "", "next_attempt_at": next, "last_error_code": code})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNotFound
	}
	document.Status = status
	document.NextAttemptAt = next
	document.LastErrorCode = code
	document.LeaseToken = ""
	return nil
}

func (r *DocumentRepository) MarkDeleted(ctx context.Context, document *domain.Document) error {
	if document == nil || !document.Status.CanTransitionTo(domain.IndexDeleted) {
		return errors.New("invalid AI deletion transition")
	}
	result := r.DB.WithContext(ctx).Model(&domain.Document{}).Where("id = ? AND status = ? AND lease_token = ?", document.ID, document.Status, document.LeaseToken).
		Updates(map[string]any{"status": domain.IndexDeleted, "lease_token": "", "next_attempt_at": nil, "last_error_code": "file_unavailable"})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNotFound
	}
	document.Status = domain.IndexDeleted
	document.NextAttemptAt = nil
	document.LeaseToken = ""
	return nil
}

func UpsertUnsupported(tx *gorm.DB, document *domain.Document) error {
	if document == nil {
		return errors.New("AI document is nil")
	}
	document.Status = domain.IndexUnsupported
	document.NextAttemptAt = nil
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "file_id"}, {Name: "file_version"}},
		DoUpdates: clause.Assignments(map[string]any{
			"user_id": document.UserID, "object_key": document.ObjectKey, "content_hash": document.ContentHash,
			"mime_type": document.MIMEType, "status": document.Status, "chunk_count": 0,
			"last_error_code": "unsupported_file_type", "lease_token": "", "next_attempt_at": nil, "indexed_at": nil,
		}),
	}).Create(document).Error
}

// QueueDeletion persists vector cleanup. In-flight leases retain their due time
// so a stale indexer cannot recreate points after cleanup has already run.
func QueueDeletion(tx *gorm.DB, fileID string, deletedVersion int64, now time.Time) error {
	if tx == nil || fileID == "" || deletedVersion < 0 {
		return errors.New("invalid AI deletion request")
	}
	nextAttempt := gorm.Expr("CASE WHEN status IN (?, ?) AND next_attempt_at > ? THEN next_attempt_at ELSE ? END", domain.IndexParsing, domain.IndexIndexing, now, now)
	return tx.Model(&domain.Document{}).
		Where("file_id = ? AND file_version <= ? AND status <> ?", fileID, deletedVersion, domain.IndexDeleted).
		Updates(map[string]any{"status": domain.IndexDeleting, "attempts": 0, "lease_token": "", "next_attempt_at": nextAttempt, "last_error_code": ""}).Error
}

func (r *DocumentRepository) UpdateStatus(ctx context.Context, id string, from, to domain.IndexStatus, errorCode string) error {
	if !from.CanTransitionTo(to) {
		return errors.New("invalid AI document status transition")
	}
	result := r.DB.WithContext(ctx).Model(&domain.Document{}).Where("id = ? AND status = ?", id, from).Updates(map[string]any{"status": to, "last_error_code": errorCode})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNotFound
	}
	return nil
}
