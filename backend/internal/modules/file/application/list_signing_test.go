package application

import (
	"context"
	"testing"
	"time"

	ports "go-cloud-storage/backend/pkg/ports"
	domain "go-cloud-storage/backend/internal/modules/file/domain"
)

type countingPresignStorage struct {
	ports.Storage
	previewCalls int
	storedCalls  int
}

func (s *countingPresignStorage) PresignedGetPreviewURL(context.Context, string, time.Duration) (string, error) {
	s.previewCalls++
	return "https://signed/full", nil
}

func (s *countingPresignStorage) PresignStoredObjectURL(context.Context, string, time.Duration) string {
	s.storedCalls++
	return "https://signed/thumb"
}

func TestResolveThumbnailURLNeverSignsFullObject(t *testing.T) {
	st := &countingPresignStorage{}
	svc := &fileService{minio: st}

	// File without distinct thumbnail must not trigger any signing.
	plain := &domain.File{Id: "1", OssObjectKey: "files/a.pdf", FileURL: "u1", ThumbnailURL: "u1"}
	if got := svc.ResolveThumbnailURL(context.Background(), plain); got != "" {
		t.Fatalf("expected empty thumb URL, got %q", got)
	}
	if st.previewCalls != 0 || st.storedCalls != 0 {
		t.Fatalf("unexpected signing calls: preview=%d stored=%d", st.previewCalls, st.storedCalls)
	}

	// File with distinct thumbnail signs thumbnail only.
	img := &domain.File{Id: "2", OssObjectKey: "files/a.png", FileURL: "u2", ThumbnailURL: "thumb2"}
	if got := svc.ResolveThumbnailURL(context.Background(), img); got != "https://signed/thumb" {
		t.Fatalf("unexpected thumb URL: %q", got)
	}
	if st.previewCalls != 0 || st.storedCalls != 1 {
		t.Fatalf("expected only stored thumb sign, preview=%d stored=%d", st.previewCalls, st.storedCalls)
	}
}
