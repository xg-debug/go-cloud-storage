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
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

const (
	MIMETextPlain    = "text/plain"
	MIMETextMarkdown = "text/markdown"
	MIMEPDF          = "application/pdf"
	MIMEDOCX         = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
)

var (
	ErrDocumentNotFound = ports.ErrDocumentNotFound
	ErrFileUnavailable  = errors.New("file unavailable")
	ErrUnsupportedFile  = errors.New("unsupported AI file type")
)

type FileReader interface {
	Get(ctx context.Context, userID int, fileID string) (*contracts.FileMetadata, error)
}

type FileLister interface {
	ListByExtensions(ctx context.Context, userID int, extensions []string, offset, limit int) ([]contracts.FileMetadata, error)
}

type DocumentRepository interface {
	Latest(ctx context.Context, userID int, fileID string) (*domain.Document, error)
	LatestByFileIDs(ctx context.Context, userID int, fileIDs []string) (map[string]domain.Document, error)
	Queue(ctx context.Context, document *domain.Document) error
}

type DocumentService struct {
	Documents     DocumentRepository
	Files         FileReader
	FileList      FileLister
	ParserVersion string
}

type BackfillSummary struct {
	Scanned      int `json:"scanned"`
	Queued       int `json:"queued"`
	AlreadyReady int `json:"alreadyReady"`
	InProgress   int `json:"inProgress"`
	Skipped      int `json:"skipped"`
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

func (s *DocumentService) Backfill(ctx context.Context, userID int) (*BackfillSummary, error) {
	if userID <= 0 || s == nil || s.Documents == nil || s.FileList == nil {
		return nil, ErrFileUnavailable
	}
	const (
		pageSize = 100
		maxScan  = 500
	)
	summary := &BackfillSummary{}
	extensions := SupportedExtensions()
	for offset := 0; offset < maxScan; offset += pageSize {
		limit := min(pageSize, maxScan-offset)
		files, err := s.FileList.ListByExtensions(ctx, userID, extensions, offset, limit)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			break
		}
		fileIDs := make([]string, 0, len(files))
		for _, file := range files {
			if !file.IsDeleted && !file.IsDir && file.OssObjectKey != "" {
				fileIDs = append(fileIDs, file.Id)
			}
		}
		existingDocs, err := s.Documents.LatestByFileIDs(ctx, userID, fileIDs)
		if err != nil {
			return nil, err
		}
		for i := range files {
			file := files[i]
			if file.IsDeleted || file.IsDir || file.OssObjectKey == "" {
				continue
			}
			summary.Scanned++
			mimeType, supported := SupportedMIME(file.Name, file.FileExtension)
			if !supported {
				summary.Skipped++
				continue
			}
			expectedVersion := fileVersionFromMetadata(&file)
			if existing, ok := existingDocs[file.Id]; ok && existing.FileVersion == expectedVersion {
				switch existing.Status {
				case domain.IndexReady:
					if s.ParserVersion == "" || existing.ParserVersion == s.ParserVersion {
						summary.AlreadyReady++
						continue
					}
				case domain.IndexPending, domain.IndexParsing, domain.IndexIndexing:
					summary.InProgress++
					continue
				case domain.IndexUnsupported:
					summary.Skipped++
					continue
				case domain.IndexFailed:
					if !IsRetryableErrorCode(existing.LastErrorCode) {
						summary.Skipped++
						continue
					}
				}
			}
			doc := DocumentFromFile(userID, &file, mimeType)
			if err := s.Documents.Queue(ctx, doc); err != nil {
				if errors.Is(err, ports.ErrIndexBusy) {
					summary.InProgress++
					continue
				}
				return nil, err
			}
			summary.Queued++
		}
		if len(files) < limit {
			break
		}
	}
	return summary, nil
}

func DocumentFromFile(userID int, file *contracts.FileMetadata, mimeType string) *domain.Document {
	return &domain.Document{
		ID: uuid.NewString(), UserID: userID, FileID: file.Id, FileVersion: fileVersionFromMetadata(file),
		ObjectKey: file.OssObjectKey, ContentHash: file.FileHash, MIMEType: mimeType, Status: domain.IndexPending,
	}
}

func fileVersionFromMetadata(file *contracts.FileMetadata) int64 {
	// ShareVersion changes on delete/restore boundaries. Adding one keeps the
	// initial version positive while preserving deterministic reindex IDs.
	version := file.ShareVersion + 1
	if version < 1 {
		version = 1
	}
	return version
}

func SupportedExtensions() []string {
	return []string{"txt", "md", "markdown", "pdf", "docx"}
}

func IsSupportedMIME(mimeType string) bool {
	switch mimeType {
	case MIMETextPlain, MIMETextMarkdown, MIMEPDF, MIMEDOCX:
		return true
	default:
		return false
	}
}

func IsRetryableErrorCode(code string) bool {
	switch code {
	case "parser_unavailable", "empty_document", "document_too_large", "invalid_document":
		return false
	default:
		return true
	}
}

func SupportedMIME(name, extension string) (string, bool) {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(extension), "."))
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	}
	switch ext {
	case "txt":
		return MIMETextPlain, true
	case "md", "markdown":
		return MIMETextMarkdown, true
	case "pdf":
		return MIMEPDF, true
	case "docx":
		return MIMEDOCX, true
	default:
		if value := mime.TypeByExtension("." + ext); value != "" {
			return value, false
		}
		return "application/octet-stream", false
	}
}
