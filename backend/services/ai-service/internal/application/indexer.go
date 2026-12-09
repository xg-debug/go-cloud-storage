package application

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	contracts "go-cloud-storage/backend/pkg/contracts"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

var ErrNoIndexWork = ports.ErrNoIndexWork

type IndexRepository interface {
	Acquire(ctx context.Context, lease time.Duration) (*domain.Document, error)
	MarkIndexing(ctx context.Context, document *domain.Document, lease time.Duration, parserVersion, embeddingModel string) error
	Complete(ctx context.Context, document *domain.Document, chunks int) error
	CompleteDeletion(ctx context.Context, document *domain.Document) error
	Fail(ctx context.Context, document *domain.Document, code string, maxAttempts int, permanent bool) error
	MarkDeleted(ctx context.Context, document *domain.Document) error
}

type ObjectReader interface {
	DownloadFile(ctx context.Context, key string) (io.ReadCloser, error)
}

type IndexProcessor struct {
	Documents      IndexRepository
	Files          FileReader
	Storage        ObjectReader
	TextParser     ports.Parser
	Embedder       ports.Embedder
	Vectors        ports.VectorStore
	Lease          time.Duration
	MaxAttempts    int
	ParserVersion  string
	EmbeddingModel string
}

// ProcessOne claims and processes at most one document. The bool reports
// whether work was claimed; processing failures are persisted before return.
func (p *IndexProcessor) ProcessOne(ctx context.Context) (bool, error) {
	if err := p.validate(); err != nil {
		return false, err
	}
	document, err := p.Documents.Acquire(ctx, p.Lease)
	if err != nil {
		if errors.Is(err, ErrNoIndexWork) {
			return false, nil
		}
		return false, err
	}
	if document.Status == domain.IndexDeleting {
		if err = p.Vectors.DeleteFileVersion(ctx, document.UserID, document.FileID, document.FileVersion); err != nil {
			return true, p.fail(ctx, document, "vector_delete_failed", false, err)
		}
		return true, p.Documents.CompleteDeletion(ctx, document)
	}
	file, err := p.Files.Get(ctx, document.UserID, document.FileID)
	if err != nil {
		return true, p.fail(ctx, document, "file_lookup_failed", false, err)
	}
	if !sameFileVersion(document.UserID, document.FileID, document.FileVersion, document.ObjectKey, file) {
		if deleteErr := p.Vectors.DeleteFileVersion(ctx, document.UserID, document.FileID, document.FileVersion); deleteErr != nil {
			return true, p.fail(ctx, document, "vector_delete_failed", false, deleteErr)
		}
		return true, p.Documents.MarkDeleted(ctx, document)
	}
	if !IsSupportedMIME(document.MIMEType) {
		return true, p.fail(ctx, document, "parser_unavailable", true, errors.New("parser is not available for "+document.MIMEType))
	}
	reader, err := p.Storage.DownloadFile(ctx, document.ObjectKey)
	if err != nil {
		return true, p.fail(ctx, document, "object_download_failed", false, err)
	}
	parsed, parseErr := p.TextParser.Parse(ctx, file.Name, document.MIMEType, reader)
	closeErr := reader.Close()
	if parseErr != nil {
		code, permanent := classifyParseError(parseErr)
		return true, p.fail(ctx, document, code, permanent, parseErr)
	}
	if closeErr != nil {
		return true, p.fail(ctx, document, "object_close_failed", false, closeErr)
	}
	texts := make([]string, len(parsed.Chunks))
	for i := range parsed.Chunks {
		pointID, pointErr := domain.ChunkPointID(document.FileID, document.FileVersion, i)
		if pointErr != nil {
			return true, p.fail(ctx, document, "chunk_id_failed", true, pointErr)
		}
		parsed.Chunks[i].PointID = pointID
		parsed.Chunks[i].UserID = document.UserID
		parsed.Chunks[i].FileID = document.FileID
		parsed.Chunks[i].FileVersion = document.FileVersion
		parsed.Chunks[i].FileName = file.Name
		parsed.Chunks[i].MIMEType = document.MIMEType
		parsed.Chunks[i].Index = i
		texts[i] = parsed.Chunks[i].Text
	}
	vectors, err := p.Embedder.Embed(ctx, texts)
	if err != nil {
		return true, p.fail(ctx, document, "embedding_failed", false, err)
	}
	if err = p.Documents.MarkIndexing(ctx, document, p.Lease, p.ParserVersion, p.EmbeddingModel); err != nil {
		return true, err
	}
	// Reindexing can produce fewer chunks. Delete the old version first so stale
	// deterministic point IDs cannot survive after a successful rebuild.
	if err = p.Vectors.DeleteFileVersion(ctx, document.UserID, document.FileID, document.FileVersion); err != nil {
		return true, p.fail(ctx, document, "vector_delete_failed", false, err)
	}
	if err = p.Vectors.Upsert(ctx, parsed.Chunks, vectors); err != nil {
		return true, p.fail(ctx, document, "vector_upsert_failed", false, err)
	}
	if err = p.Documents.Complete(ctx, document, len(parsed.Chunks)); err != nil {
		return true, err
	}
	return true, nil
}

func (p *IndexProcessor) fail(ctx context.Context, document *domain.Document, code string, permanent bool, cause error) error {
	if err := p.Documents.Fail(ctx, document, code, p.MaxAttempts, permanent); err != nil {
		return errors.Join(cause, fmt.Errorf("persist indexing failure: %w", err))
	}
	return cause
}

func (p *IndexProcessor) validate() error {
	if p == nil || p.Documents == nil || p.Files == nil || p.Storage == nil || p.TextParser == nil || p.Embedder == nil || p.Vectors == nil {
		return errors.New("incomplete AI index processor")
	}
	if p.Lease <= 0 || p.MaxAttempts < 1 || p.ParserVersion == "" || p.EmbeddingModel == "" {
		return errors.New("invalid AI index processor settings")
	}
	return nil
}

func classifyParseError(err error) (string, bool) {
	switch {
	case errors.Is(err, ports.ErrParserUnavailable):
		return "parser_unavailable", true
	case errors.Is(err, ports.ErrEmptyDocument):
		return "empty_document", true
	case errors.Is(err, ports.ErrDocumentTooLarge):
		return "document_too_large", true
	case errors.Is(err, ports.ErrInvalidDocument):
		return "invalid_document", true
	default:
		return "parse_failed", false
	}
}

func sameFileVersion(userID int, fileID string, fileVersion int64, objectKey string, file *contracts.FileMetadata) bool {
	if file == nil || file.IsDeleted || file.IsDir || file.UserId != userID || file.Id != fileID || (objectKey != "" && file.OssObjectKey != objectKey) {
		return false
	}
	version := file.ShareVersion + 1
	if version < 1 {
		version = 1
	}
	return version == fileVersion
}
