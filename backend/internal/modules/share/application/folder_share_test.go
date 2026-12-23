package application

import (
	"context"
	"errors"
	"testing"
	"time"

	contracts "go-cloud-storage/backend/pkg/contracts"
	domain "go-cloud-storage/backend/internal/modules/share/domain"
)

type folderShareFilesStub struct {
	files    map[string]contracts.FileMetadata
	children map[string][]contracts.FileMetadata
	within   map[string]bool
}

func (f *folderShareFilesStub) GetUserFileByID(userID int, id string) (*contracts.FileMetadata, error) {
	item, ok := f.files[id]
	if !ok || item.UserId != userID || item.IsDeleted {
		return nil, errors.New("not found")
	}
	copy := item
	return &copy, nil
}

func (f *folderShareFilesStub) GetFileByIds(ids []string) ([]contracts.FileMetadata, error) {
	out := make([]contracts.FileMetadata, 0, len(ids))
	for _, id := range ids {
		if item, ok := f.files[id]; ok {
			out = append(out, item)
		}
	}
	return out, nil
}

func (f *folderShareFilesStub) ListFolderChildren(_ context.Context, _ int, folderID string, _, _ int) ([]contracts.FileMetadata, int64, error) {
	list := f.children[folderID]
	return list, int64(len(list)), nil
}

func (f *folderShareFilesStub) IsWithinFolder(_ context.Context, _ int, rootID, targetID string) (bool, error) {
	if rootID == targetID {
		return true, nil
	}
	return f.within[rootID+":"+targetID], nil
}

type folderShareRepoStub struct {
	shareListRepo
	share *domain.Share
}

func (r folderShareRepoStub) IsShared(string) (bool, *domain.Share) { return false, nil }
func (r folderShareRepoStub) CreateShare(s *domain.Share) (*domain.Share, error) {
	return s, nil
}
func (r folderShareRepoStub) GetShareByToken(string) (*domain.Share, error) { return r.share, nil }
func (r folderShareRepoStub) IncrementAccessCount(int) error                { return nil }
func (r folderShareRepoStub) IncrementDownloadCount(int) error              { return nil }

func TestCreateFolderShareAllowsFolderAndRejectsRoot(t *testing.T) {
	files := &folderShareFilesStub{
		files: map[string]contracts.FileMetadata{
			"root":   {Id: "root", UserId: 1, Name: "/", IsDir: true},
			"folder": {Id: "folder", UserId: 1, Name: "Photos", IsDir: true, ParentId: contracts.NullableString{String: "root", Valid: true}, ShareVersion: 1},
		},
	}
	svc := NewShareService(folderShareRepoStub{}, files, nil, nil)
	if _, err := svc.CreateShare(1, "root", 7, ""); err == nil {
		t.Fatal("root folder share must be rejected")
	}
	share, err := svc.CreateShare(1, "folder", 7, "")
	if err != nil || share.FileId != "folder" {
		t.Fatalf("expected folder share creation to succeed, share=%+v err=%v", share, err)
	}
}

func TestFolderShareEnforcesSubtreeBoundaryAndRelativeBreadcrumbs(t *testing.T) {
	now := time.Now()
	files := &folderShareFilesStub{
		files: map[string]contracts.FileMetadata{
			"ancestor": {Id: "ancestor", UserId: 1, Name: "PrivateRoot", IsDir: true},
			"root":     {Id: "root", UserId: 1, Name: "SharedAlbum", IsDir: true, ParentId: contracts.NullableString{String: "ancestor", Valid: true}, ShareVersion: 1},
			"sub":      {Id: "sub", UserId: 1, Name: "2026", IsDir: true, ParentId: contracts.NullableString{String: "root", Valid: true}},
			"inside":   {Id: "inside", UserId: 1, Name: "pic.png", IsDir: false, FileExtension: "png", OssObjectKey: "k-in", FileURL: "url-in", UpdatedAt: now},
			"outside":  {Id: "outside", UserId: 1, Name: "secret.pdf", IsDir: false, FileExtension: "pdf", OssObjectKey: "k-out", FileURL: "url-out", UpdatedAt: now},
		},
		children: map[string][]contracts.FileMetadata{
			"root": {{Id: "sub", Name: "2026", IsDir: true, UpdatedAt: now}, {Id: "inside", Name: "pic.png", IsDir: false, FileExtension: "png", UpdatedAt: now}},
			"sub":  {{Id: "inside", Name: "pic.png", IsDir: false, FileExtension: "png", UpdatedAt: now}},
		},
		within: map[string]bool{
			"root:sub":    true,
			"root:inside": true,
		},
	}
	share := &domain.Share{Id: 1, UserId: 1, FileId: "root", FileVersion: 1, ShareToken: "tok"}
	svc := NewShareService(folderShareRepoStub{share: share}, files, nil, nil)

	access, err := svc.AccessShare("tok", "")
	if err != nil || !access.IsDir || len(access.Items) != 2 {
		t.Fatalf("expected folder access with 2 items, access=%+v err=%v", access, err)
	}

	listing, err := svc.ListSharedFolder("tok", "", "sub", 1, 50)
	if err != nil {
		t.Fatalf("ListSharedFolder(sub) failed: %v", err)
	}
	if len(listing.Breadcrumbs) != 2 || listing.Breadcrumbs[0].Name != "SharedAlbum" || listing.Breadcrumbs[1].Name != "2026" {
		t.Fatalf("breadcrumbs leaked ancestor or wrong order: %+v", listing.Breadcrumbs)
	}

	// Out-of-subtree access must be rejected across list, preview, and download.
	if _, err := svc.ListSharedFolder("tok", "", "ancestor", 1, 50); err == nil {
		t.Fatal("expected out-of-subtree folder listing to fail")
	}
	if _, err := svc.PreviewSharedFile("tok", "", "outside"); err == nil {
		t.Fatal("expected out-of-subtree preview to fail")
	}
	if _, err := svc.DownloadSharedFile("tok", "", "outside"); err == nil {
		t.Fatal("expected out-of-subtree download to fail")
	}

	// Inside file download works.
	dl, err := svc.DownloadSharedFile("tok", "", "inside")
	if err != nil || dl != "url-in" {
		t.Fatalf("expected inside download URL, got dl=%q err=%v", dl, err)
	}
}
