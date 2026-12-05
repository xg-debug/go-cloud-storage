package ports

import (
	"context"
	"errors"
	"io"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
)

var (
	ErrNoIndexWork  = errors.New("no AI indexing work available")
	ErrFileNotFound = errors.New("file not found")
)

type ParsedDocument struct {
	FileID      string
	FileVersion int64
	Chunks      []domain.Chunk
}

type Parser interface {
	Parse(ctx context.Context, name, mimeType string, content io.Reader) (*ParsedDocument, error)
}

type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

type SearchFilter struct {
	UserID      int
	FileID      string
	FileVersion int64
	MIMETypes   []string
}

type SearchResult struct {
	Chunk domain.Chunk
	Score float32
}

type VectorStore interface {
	Upsert(ctx context.Context, chunks []domain.Chunk, vectors [][]float32) error
	Search(ctx context.Context, vector []float32, filter SearchFilter, limit int) ([]SearchResult, error)
	DeleteFileVersion(ctx context.Context, userID int, fileID string, fileVersion int64) error
}

type DocumentRepository interface {
	Find(ctx context.Context, userID int, fileID string, fileVersion int64) (*domain.Document, error)
	Save(ctx context.Context, document *domain.Document) error
	UpdateStatus(ctx context.Context, id string, from, to domain.IndexStatus, errorCode string) error
}

type GenerationRequest struct {
	System    string
	Prompt    string
	MaxTokens int
}

type GenerationEvent struct {
	Delta string
	Done  bool
}

type ChatModel interface {
	Stream(ctx context.Context, request GenerationRequest) (<-chan GenerationEvent, error)
}
