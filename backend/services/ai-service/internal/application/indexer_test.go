package application

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	contracts "go-cloud-storage/backend/pkg/contracts"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type indexRepoFake struct {
	document  *domain.Document
	completed int
	failed    string
	indexing  bool
	deleted   bool
}

func (r *indexRepoFake) Acquire(context.Context, time.Duration) (*domain.Document, error) {
	if r.document == nil {
		return nil, ErrNoIndexWork
	}
	if r.document.Status != domain.IndexDeleting {
		r.document.Status = domain.IndexParsing
	}
	r.document.Attempts++
	r.document.LeaseToken = "lease"
	return r.document, nil
}
func (r *indexRepoFake) MarkIndexing(_ context.Context, d *domain.Document, _ time.Duration, _, _ string) error {
	d.Status = domain.IndexIndexing
	r.indexing = true
	return nil
}
func (r *indexRepoFake) Complete(_ context.Context, d *domain.Document, count int) error {
	d.Status = domain.IndexReady
	r.completed = count
	return nil
}
func (r *indexRepoFake) CompleteDeletion(_ context.Context, d *domain.Document) error {
	d.Status = domain.IndexDeleted
	r.deleted = true
	return nil
}
func (r *indexRepoFake) Fail(_ context.Context, d *domain.Document, code string, _ int, _ bool) error {
	d.Status = domain.IndexFailed
	r.failed = code
	return nil
}
func (r *indexRepoFake) MarkDeleted(_ context.Context, d *domain.Document) error {
	d.Status = domain.IndexDeleted
	r.deleted = true
	return nil
}

type fileReaderFake struct {
	file *contracts.FileMetadata
	err  error
}

func (f fileReaderFake) Get(context.Context, int, string) (*contracts.FileMetadata, error) {
	return f.file, f.err
}

type objectReaderFake struct{ value string }

func (o objectReaderFake) DownloadFile(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(o.value)), nil
}

type parserFake struct{}

func (parserFake) Parse(context.Context, string, string, io.Reader) (*ports.ParsedDocument, error) {
	return &ports.ParsedDocument{Chunks: []domain.Chunk{{Text: "first"}, {Text: "second"}}}, nil
}

type embedderFake struct{}

func (embedderFake) Embed(_ context.Context, texts []string) ([][]float32, error) {
	return make([][]float32, len(texts)), nil
}

type vectorFake struct {
	deleted bool
	chunks  []domain.Chunk
}

func (v *vectorFake) Upsert(_ context.Context, chunks []domain.Chunk, _ [][]float32) error {
	v.chunks = chunks
	return nil
}
func (v *vectorFake) Search(context.Context, []float32, ports.SearchFilter, int) ([]ports.SearchResult, error) {
	return nil, nil
}
func (v *vectorFake) DeleteFileVersion(context.Context, int, string, int64) error {
	v.deleted = true
	return nil
}

func TestIndexProcessorCompletesTextDocument(t *testing.T) {
	document := &domain.Document{ID: "job", UserID: 5, FileID: "file", FileVersion: 1, ObjectKey: "object", MIMEType: "text/plain", Status: domain.IndexPending}
	repository := &indexRepoFake{document: document}
	vectors := &vectorFake{}
	processor := &IndexProcessor{Documents: repository, Files: fileReaderFake{file: &contracts.FileMetadata{Id: "file", UserId: 5, Name: "note.txt", OssObjectKey: "object"}}, Storage: objectReaderFake{"text"}, TextParser: parserFake{}, Embedder: embedderFake{}, Vectors: vectors, Lease: time.Minute, MaxAttempts: 3, ParserVersion: "plain-v1", EmbeddingModel: "test"}
	worked, err := processor.ProcessOne(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !worked || repository.completed != 2 || !repository.indexing || !vectors.deleted || len(vectors.chunks) != 2 {
		t.Fatalf("indexing did not complete: repo=%#v vectors=%#v", repository, vectors)
	}
	if vectors.chunks[0].UserID != 5 || vectors.chunks[0].PointID == "" {
		t.Fatalf("chunk metadata missing: %#v", vectors.chunks[0])
	}
}

func TestIndexProcessorRejectsUnavailableParserWithoutRetrying(t *testing.T) {
	document := &domain.Document{ID: "job", UserID: 5, FileID: "file", FileVersion: 1, ObjectKey: "object", MIMEType: "image/png", Status: domain.IndexPending}
	repository := &indexRepoFake{document: document}
	processor := &IndexProcessor{Documents: repository, Files: fileReaderFake{file: &contracts.FileMetadata{Id: "file", UserId: 5, Name: "photo.png", OssObjectKey: "object"}}, Storage: objectReaderFake{"png"}, TextParser: parserFake{}, Embedder: embedderFake{}, Vectors: &vectorFake{}, Lease: time.Minute, MaxAttempts: 3, ParserVersion: "multi-v1", EmbeddingModel: "test"}
	worked, err := processor.ProcessOne(context.Background())
	if !worked || err == nil || repository.failed != "parser_unavailable" {
		t.Fatalf("expected permanent parser failure, worked=%v err=%v code=%q", worked, err, repository.failed)
	}
}

type errorParserFake struct{ err error }

func (p errorParserFake) Parse(context.Context, string, string, io.Reader) (*ports.ParsedDocument, error) {
	return nil, p.err
}

func TestIndexProcessorCompletesPDFAndClassifiesPermanentParseFailures(t *testing.T) {
	doc := &domain.Document{ID: "job-pdf", UserID: 5, FileID: "pdf-file", FileVersion: 1, ObjectKey: "object", MIMEType: MIMEPDF, Status: domain.IndexPending}
	repo := &indexRepoFake{document: doc}
	vectors := &vectorFake{}
	processor := &IndexProcessor{Documents: repo, Files: fileReaderFake{file: &contracts.FileMetadata{Id: "pdf-file", UserId: 5, Name: "report.pdf", OssObjectKey: "object"}}, Storage: objectReaderFake{"%PDF"}, TextParser: parserFake{}, Embedder: embedderFake{}, Vectors: vectors, Lease: time.Minute, MaxAttempts: 3, ParserVersion: "multi-v1", EmbeddingModel: "test"}
	worked, err := processor.ProcessOne(context.Background())
	if err != nil || !worked || repo.completed != 2 {
		t.Fatalf("expected pdf indexing to succeed: worked=%v err=%v completed=%d", worked, err, repo.completed)
	}

	for _, tc := range []struct {
		err  error
		code string
	}{
		{ports.ErrEmptyDocument, "empty_document"},
		{ports.ErrDocumentTooLarge, "document_too_large"},
		{ports.ErrInvalidDocument, "invalid_document"},
	} {
		failedDoc := &domain.Document{ID: "job-" + tc.code, UserID: 5, FileID: "file", FileVersion: 1, ObjectKey: "object", MIMEType: MIMEPDF, Status: domain.IndexPending}
		failRepo := &indexRepoFake{document: failedDoc}
		failProc := &IndexProcessor{Documents: failRepo, Files: fileReaderFake{file: &contracts.FileMetadata{Id: "file", UserId: 5, Name: "bad.pdf", OssObjectKey: "object"}}, Storage: objectReaderFake{"%PDF"}, TextParser: errorParserFake{err: tc.err}, Embedder: embedderFake{}, Vectors: &vectorFake{}, Lease: time.Minute, MaxAttempts: 3, ParserVersion: "multi-v1", EmbeddingModel: "test"}
		if _, err := failProc.ProcessOne(context.Background()); err == nil || failRepo.failed != tc.code {
			t.Fatalf("expected code %s, got %q (err=%v)", tc.code, failRepo.failed, err)
		}
	}
}

func TestIndexProcessorDeletesStaleFileVersion(t *testing.T) {
	document := &domain.Document{ID: "job", UserID: 5, FileID: "file", FileVersion: 1, ObjectKey: "old", MIMEType: "text/plain", Status: domain.IndexPending}
	repository := &indexRepoFake{document: document}
	vectors := &vectorFake{}
	processor := &IndexProcessor{Documents: repository, Files: fileReaderFake{file: &contracts.FileMetadata{Id: "file", UserId: 5, Name: "note.txt", OssObjectKey: "new"}}, Storage: objectReaderFake{}, TextParser: parserFake{}, Embedder: embedderFake{}, Vectors: vectors, Lease: time.Minute, MaxAttempts: 3, ParserVersion: "plain-v1", EmbeddingModel: "test"}
	worked, err := processor.ProcessOne(context.Background())
	if err != nil || !worked || !repository.deleted || !vectors.deleted {
		t.Fatalf("stale version not deleted: err=%v repo=%#v vectors=%#v", err, repository, vectors)
	}
}

func TestIndexProcessorCompletesQueuedVectorDeletion(t *testing.T) {
	document := &domain.Document{ID: "job", UserID: 5, FileID: "file", FileVersion: 1, Status: domain.IndexDeleting}
	repository := &indexRepoFake{document: document}
	vectors := &vectorFake{}
	processor := &IndexProcessor{Documents: repository, Files: fileReaderFake{}, Storage: objectReaderFake{}, TextParser: parserFake{}, Embedder: embedderFake{}, Vectors: vectors, Lease: time.Minute, MaxAttempts: 3, ParserVersion: "plain-v1", EmbeddingModel: "test"}
	worked, err := processor.ProcessOne(context.Background())
	if err != nil || !worked || !repository.deleted || !vectors.deleted {
		t.Fatalf("queued deletion did not complete: err=%v repo=%#v vectors=%#v", err, repository, vectors)
	}
}
