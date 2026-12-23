package bootstrap

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	aiPorts "go-cloud-storage/backend/internal/modules/ai/ports"
	shareRepoPkg "go-cloud-storage/backend/internal/modules/share/adapters/repository"
)

type stubShareRepo struct {
	shareRepoPkg.ShareRepository
	deleted []string
}

func (s *stubShareRepo) DeleteBatch(_ *gorm.DB, ids []string) error {
	s.deleted = append(s.deleted, ids...)
	return nil
}

func TestDirectShareIndexSkipsOutboxWhenEventsDisabled(t *testing.T) {
	shares := &stubShareRepo{}
	idx := &directShareIndex{shares: shares, emitEvents: false}
	if err := idx.DeleteBatch(&gorm.DB{}, []string{"f1", "f2"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(shares.deleted) != 2 || shares.deleted[0] != "f1" || shares.deleted[1] != "f2" {
		t.Fatalf("expected share invalidation for [f1 f2], got %v", shares.deleted)
	}
}

func TestDirectShareIndexDeleteBatchRequiresTransaction(t *testing.T) {
	idx := &directShareIndex{}
	if err := idx.DeleteBatch(nil, []string{"f1"}); err == nil {
		t.Fatal("expected error when DeleteBatch called without transaction")
	}
	if err := idx.DeleteBatch(&gorm.DB{}, nil); err != nil {
		t.Fatalf("expected nil for empty ids, got %v", err)
	}
}

func TestDirectShareFileReaderEmptyIDs(t *testing.T) {
	reader := &directShareFileReader{}
	files, err := reader.GetFileByIds(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("expected empty result for empty ids, got %+v", files)
	}
}

func TestDirectAIFileReaderGuards(t *testing.T) {
	reader := &directAIFileReader{}
	if _, err := reader.Get(context.Background(), 1, "f1"); !errors.Is(err, aiPorts.ErrFileNotFound) {
		t.Fatalf("expected ErrFileNotFound, got %v", err)
	}
	ids, err := reader.ListSubtreeFileIDs(context.Background(), 1, "", []string{".pdf", "PDF"}, 10)
	if err != nil || len(ids) != 0 {
		t.Fatalf("expected empty subtree ids, got %v err=%v", ids, err)
	}
	exts := normalizeExtensions([]string{".PDF", "pdf", " txt ", ""})
	if len(exts) != 2 || exts[0] != "pdf" || exts[1] != "txt" {
		t.Fatalf("unexpected normalized extensions: %v", exts)
	}
}

func TestProvisionUserStorageValidatesArguments(t *testing.T) {
	provision := provisionUserStorage(10)
	if err := provision(nil, 0, "root"); err == nil {
		t.Fatal("expected error for invalid user ID")
	}
	if err := provision(nil, 1, ""); err == nil {
		t.Fatal("expected error for empty root folder ID")
	}
}
