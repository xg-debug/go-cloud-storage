package application

import (
	"context"
	"testing"

	contracts "go-cloud-storage/backend/pkg/contracts"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type documentRepoFake struct {
	latest   map[string]domain.Document
	queued   []*domain.Document
	busyIDs  map[string]bool
	latestFn func(string) (*domain.Document, error)
}

func (r *documentRepoFake) Latest(_ context.Context, _ int, fileID string) (*domain.Document, error) {
	if r.latestFn != nil {
		return r.latestFn(fileID)
	}
	doc, ok := r.latest[fileID]
	if !ok {
		return nil, ErrDocumentNotFound
	}
	copy := doc
	return &copy, nil
}

func (r *documentRepoFake) LatestByFileIDs(_ context.Context, _ int, fileIDs []string) (map[string]domain.Document, error) {
	out := make(map[string]domain.Document, len(fileIDs))
	for _, id := range fileIDs {
		if doc, ok := r.latest[id]; ok {
			out[id] = doc
		}
	}
	return out, nil
}

func (r *documentRepoFake) Queue(_ context.Context, document *domain.Document) error {
	if r.busyIDs[document.FileID] {
		return ports.ErrIndexBusy
	}
	r.queued = append(r.queued, document)
	return nil
}

type fileListerFake struct {
	files []contracts.FileMetadata
}

func (f fileListerFake) ListByExtensions(_ context.Context, _ int, _ []string, offset, limit int) ([]contracts.FileMetadata, error) {
	if offset >= len(f.files) {
		return nil, nil
	}
	end := min(offset+limit, len(f.files))
	return f.files[offset:end], nil
}

func TestSupportedMIMEReflectsCurrentParserAvailability(t *testing.T) {
	for _, name := range []string{"notes.txt", "README.md", "guide.markdown", "paper.pdf", "report.docx"} {
		if _, ok := SupportedMIME(name, ""); !ok {
			t.Fatalf("expected %s to be supported", name)
		}
	}
	for _, name := range []string{"photo.png", "archive.zip"} {
		if _, ok := SupportedMIME(name, ""); ok {
			t.Fatalf("%s must remain unsupported until its parser is wired", name)
		}
	}
}

func TestDocumentServiceBackfillQueuesOnlyMissingAndRetryable(t *testing.T) {
	repo := &documentRepoFake{
		latest: map[string]domain.Document{
			"f-ready":     {FileID: "f-ready", FileVersion: 1, Status: domain.IndexReady},
			"f-indexing":  {FileID: "f-indexing", FileVersion: 1, Status: domain.IndexIndexing},
			"f-perm-fail": {FileID: "f-perm-fail", FileVersion: 1, Status: domain.IndexFailed, LastErrorCode: "empty_document"},
			"f-retry":     {FileID: "f-retry", FileVersion: 1, Status: domain.IndexFailed, LastErrorCode: "embedding_failed"},
			"f-stale":     {FileID: "f-stale", FileVersion: 1, Status: domain.IndexReady},
		},
		busyIDs: map[string]bool{"f-busy": true},
	}
	lister := fileListerFake{
		files: []contracts.FileMetadata{
			{Id: "f-ready", UserId: 7, Name: "a.pdf", FileExtension: "pdf", OssObjectKey: "k1", ShareVersion: 0},
			{Id: "f-indexing", UserId: 7, Name: "b.docx", FileExtension: "docx", OssObjectKey: "k2", ShareVersion: 0},
			{Id: "f-perm-fail", UserId: 7, Name: "scan.pdf", FileExtension: "pdf", OssObjectKey: "k3", ShareVersion: 0},
			{Id: "f-retry", UserId: 7, Name: "c.txt", FileExtension: "txt", OssObjectKey: "k4", ShareVersion: 0},
			{Id: "f-stale", UserId: 7, Name: "restored.md", FileExtension: "md", OssObjectKey: "k5", ShareVersion: 1},
			{Id: "f-missing", UserId: 7, Name: "new.pdf", FileExtension: "pdf", OssObjectKey: "k6", ShareVersion: 0},
			{Id: "f-busy", UserId: 7, Name: "busy.txt", FileExtension: "txt", OssObjectKey: "k7", ShareVersion: 0},
		},
	}
	svc := &DocumentService{Documents: repo, FileList: lister}
	summary, err := svc.Backfill(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Scanned != 7 || summary.AlreadyReady != 1 || summary.InProgress != 2 || summary.Skipped != 1 || summary.Queued != 3 {
		t.Fatalf("unexpected backfill summary: %+v", summary)
	}
	if len(repo.queued) != 3 {
		t.Fatalf("expected 3 queued docs, got %d", len(repo.queued))
	}
}

func TestDocumentServiceBackfillUpgradesStaleParserVersion(t *testing.T) {
	repo := &documentRepoFake{
		latest: map[string]domain.Document{
			"f-old": {FileID: "f-old", FileVersion: 1, Status: domain.IndexReady, ParserVersion: "multi-v1"},
			"f-new": {FileID: "f-new", FileVersion: 1, Status: domain.IndexReady, ParserVersion: "multi-v2"},
		},
	}
	lister := fileListerFake{
		files: []contracts.FileMetadata{
			{Id: "f-old", UserId: 7, Name: "old.pdf", FileExtension: "pdf", OssObjectKey: "k1"},
			{Id: "f-new", UserId: 7, Name: "new.pdf", FileExtension: "pdf", OssObjectKey: "k2"},
		},
	}
	svc := &DocumentService{Documents: repo, FileList: lister, ParserVersion: "multi-v2"}
	summary, err := svc.Backfill(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if summary.AlreadyReady != 1 || summary.Queued != 1 || len(repo.queued) != 1 || repo.queued[0].FileID != "f-old" {
		t.Fatalf("expected only stale parser version to re-queue, got summary=%+v queued=%+v", summary, repo.queued)
	}
}
