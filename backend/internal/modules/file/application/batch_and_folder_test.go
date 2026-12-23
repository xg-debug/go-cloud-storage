package application

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	repository "go-cloud-storage/backend/internal/modules/file/adapters/repository"
	domain "go-cloud-storage/backend/internal/modules/file/domain"
)

type stubFolderPathRepo struct {
	repository.FileRepository
	items map[string]*domain.File // key: parentId + "/" + name
	byID  map[string]*domain.File
	seq   int
}

func newStubFolderPathRepo() *stubFolderPathRepo {
	return &stubFolderPathRepo{
		items: map[string]*domain.File{},
		byID:  map[string]*domain.File{},
	}
}

func (r *stubFolderPathRepo) key(parentID, name string) string { return parentID + "/" + name }

func (r *stubFolderPathRepo) GetUserFileByID(userID int, id string) (*domain.File, error) {
	f, ok := r.byID[id]
	if !ok || f.UserId != userID {
		return nil, errors.New("not found")
	}
	return f, nil
}

func (r *stubFolderPathRepo) GetFileByParentAndName(_ context.Context, userID int, parentID, name string) (*domain.File, error) {
	f := r.items[r.key(parentID, name)]
	if f == nil || f.UserId != userID {
		return nil, nil
	}
	return f, nil
}

func (r *stubFolderPathRepo) CreateFolder(userID int, name, parentID string) (*domain.File, error) {
	r.seq++
	id := "folder-" + string(rune('0'+r.seq))
	f := &domain.File{Id: id, UserId: userID, Name: name, IsDir: true, ParentId: sql.NullString{String: parentID, Valid: parentID != ""}}
	r.items[r.key(parentID, name)] = f
	r.byID[id] = f
	return f, nil
}

func TestNormalizeBatchIDs(t *testing.T) {
	ids, err := normalizeBatchIDs([]string{" a ", "b", "a", "", "c"})
	if err != nil || len(ids) != 3 || ids[0] != "a" || ids[1] != "b" || ids[2] != "c" {
		t.Fatalf("unexpected ids=%v err=%v", ids, err)
	}
	if _, err := normalizeBatchIDs(nil); err == nil {
		t.Fatal("expected error for empty batch IDs")
	}
	tooMany := make([]string, maxBatchOpItems+1)
	for i := range tooMany {
		tooMany[i] = string(rune('a' + (i % 26))) + "-" + string(rune(i))
	}
	if _, err := normalizeBatchIDs(tooMany); err == nil {
		t.Fatal("expected error when exceeding maxBatchOpItems")
	}
}

func TestEnsureFolderPathCreatesIdempotentlyAndRejectsTraversal(t *testing.T) {
	repo := newStubFolderPathRepo()
	svc := &fileService{fileRepo: repo}

	id1, created1, err := svc.EnsureFolderPath(context.Background(), 1, "", "Photos/2026/Summer")
	if err != nil || created1 != 3 || id1 == "" {
		t.Fatalf("first call failed: id=%q created=%d err=%v", id1, created1, err)
	}
	id2, created2, err := svc.EnsureFolderPath(context.Background(), 1, "", "Photos/2026/Summer")
	if err != nil || created2 != 0 || id2 != id1 {
		t.Fatalf("idempotent call mismatch: id=%q want=%q created=%d err=%v", id2, id1, created2, err)
	}

	// Reject path traversal segments.
	if _, _, err := svc.EnsureFolderPath(context.Background(), 1, "", "Photos/../Secrets"); err == nil {
		t.Fatal("expected path traversal rejection")
	}

	// Reject excessive depth.
	deep := strings.Repeat("a/", maxEnsureFolderDepth+1) + "leaf"
	if _, _, err := svc.EnsureFolderPath(context.Background(), 1, "", deep); err == nil {
		t.Fatal("expected depth limit error")
	}

	// Reject collision with an existing regular file.
	repo.items["/notes.txt"] = &domain.File{Id: "file-1", UserId: 1, Name: "notes.txt", IsDir: false}
	if _, _, err := svc.EnsureFolderPath(context.Background(), 1, "", "notes.txt/sub"); err == nil {
		t.Fatal("expected collision error with regular file")
	}
}
