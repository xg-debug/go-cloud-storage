package ports

import (
	"context"
	"errors"
	"io"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
)

var (
	ErrNoIndexWork       = errors.New("no AI indexing work available")
	ErrIndexBusy         = errors.New("AI document is currently being processed")
	ErrDocumentNotFound  = errors.New("AI document not found")
	ErrSummaryNotFound   = errors.New("AI document summary not found")
	ErrFileNotFound      = errors.New("file not found")
	ErrParserUnavailable = errors.New("parser unavailable for document type")
	ErrDocumentTooLarge  = errors.New("document exceeds parser size limit")
	ErrInvalidDocument   = errors.New("document is invalid or unreadable")
	ErrEmptyDocument     = errors.New("document contains no indexable text")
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
	FileIDs     []string
	FileVersion int64
	MIMETypes   []string
}

type SearchSnippet struct {
	Score   float32
	Page    int
	Heading string
	Text    string
	Index   int
}

type SearchResult struct {
	Chunk      domain.Chunk
	Score      float32
	MatchCount int
	Matches    []SearchSnippet
}

type VectorStore interface {
	Upsert(ctx context.Context, chunks []domain.Chunk, vectors [][]float32) error
	Search(ctx context.Context, vector []float32, filter SearchFilter, limit int) ([]SearchResult, error)
	DeleteFileVersion(ctx context.Context, userID int, fileID string, fileVersion int64) error
}

type GroupedVectorStore interface {
	SearchGrouped(ctx context.Context, vector []float32, filter SearchFilter, limit, groupSize int) ([]SearchResult, error)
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

type TextGenerator interface {
	Generate(ctx context.Context, request GenerationRequest) (string, error)
}

type ChunkReader interface {
	ListFileVersionChunks(ctx context.Context, userID int, fileID string, fileVersion int64, limit int) ([]domain.Chunk, error)
}
