package application

import (
	"context"
	"errors"
	"mime"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	contracts "go-cloud-storage/backend/pkg/contracts"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
)

var (
	ErrDocumentNotFound = errors.New("AI document not found")
	ErrFileUnavailable  = errors.New("file unavailable")
	ErrUnsupportedFile  = errors.New("unsupported AI file type")
)

type FileReader interface {
	Get(ctx context.Context, userID int, fileID string) (*contracts.FileMetadata, error)
}

type DocumentRepository interface {
	Latest(ctx context.Context, userID int, fileID string) (*domain.Document, error)
	Queue(ctx context.Context, document *domain.Document) error
}

type DocumentService struct {
	Documents DocumentRepository
	Files     FileReader
}

func (s *DocumentService) Status(ctx context.Context, userID int, fileID string) (*domain.Document, error) {
	if userID <= 0 || strings.TrimSpace(fileID) == "" {
		return nil, ErrDocumentNotFound
	}
	return s.Documents.Latest(ctx, userID, fileID)
}

func (s *DocumentService) Reindex(ctx context.Context, userID int, fileID string) (*domain.Document, error) {
	file, err := s.Files.Get(ctx, userID, fileID)
	if err != nil || file == nil || file.IsDeleted || file.IsDir || file.OssObjectKey == "" {
		return nil, ErrFileUnavailable
	}
	mimeType, ok := SupportedMIME(file.Name, file.FileExtension)
	if !ok {
		return nil, ErrUnsupportedFile
	}
	document := DocumentFromFile(userID, file, mimeType)
	if err = s.Documents.Queue(ctx, document); err != nil {
		return nil, err
	}
	return document, nil
}

func DocumentFromFile(userID int, file *contracts.FileMetadata, mimeType string) *domain.Document {
	// ShareVersion changes on delete/restore boundaries. Adding one keeps the
	// initial version positive while preserving deterministic reindex IDs.
	version := file.ShareVersion + 1
	if version < 1 {
		version = 1
	}
	return &domain.Document{
		ID: uuid.NewString(), UserID: userID, FileID: file.Id, FileVersion: version,
		ObjectKey: file.OssObjectKey, ContentHash: file.FileHash, MIMEType: mimeType, Status: domain.IndexPending,
	}
}

func SupportedMIME(name, extension string) (string, bool) {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(extension), "."))
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	}
	switch ext {
	case "txt":
		return "text/plain", true
	case "md", "markdown":
		return "text/markdown", true
	case "pdf":
		return "application/pdf", false
	case "docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document", false
	default:
		if value := mime.TypeByExtension("." + ext); value != "" {
			return value, false
		}
		return "application/octet-stream", false
	}
}
