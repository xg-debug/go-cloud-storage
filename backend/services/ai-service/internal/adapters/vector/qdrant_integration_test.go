package vector

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

func TestQdrantIntegrationLifecycle(t *testing.T) {
	endpoint := os.Getenv("GCS_QDRANT_INTEGRATION_URL")
	if endpoint == "" {
		t.Skip("set GCS_QDRANT_INTEGRATION_URL to run the real Qdrant lifecycle test")
	}
	const dimensions = 1024
	collection := fmt.Sprintf("cloudbox_integration_%d", time.Now().UnixNano())
	store, err := NewQdrant(endpoint, os.Getenv("GCS_QDRANT_API_KEY"), collection, dimensions)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	defer func() {
		status, cleanupErr := store.do(context.Background(), http.MethodDelete, store.collectionPath(), nil, nil)
		if cleanupErr != nil || status/100 != 2 {
			t.Errorf("cleanup collection: status=%d error=%v", status, cleanupErr)
		}
	}()
	if err = store.EnsureCollection(ctx); err != nil {
		t.Fatal(err)
	}
	one := make([]float32, dimensions)
	two := make([]float32, dimensions)
	one[0] = 1
	two[1] = 1
	chunks := []domain.Chunk{
		{PointID: "11111111-1111-4111-8111-111111111111", UserID: 101, FileID: "file-a", FileVersion: 1, FileName: "a.txt", MIMEType: "text/plain", Text: "alpha"},
		{PointID: "22222222-2222-4222-8222-222222222222", UserID: 202, FileID: "file-b", FileVersion: 1, FileName: "b.txt", MIMEType: "text/plain", Text: "private beta"},
	}
	if err = store.Upsert(ctx, chunks, [][]float32{one, one}); err != nil {
		t.Fatal(err)
	}
	results, err := store.Search(ctx, one, ports.SearchFilter{UserID: 101}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Chunk.FileID != "file-a" {
		t.Fatalf("tenant isolation failed: %#v", results)
	}
	results, err = store.Search(ctx, two, ports.SearchFilter{UserID: 101}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Chunk.FileID != "file-a" {
		t.Fatalf("unexpected user-scoped search: %#v", results)
	}
	if err = store.DeleteFileVersion(ctx, 101, "file-a", 1); err != nil {
		t.Fatal(err)
	}
	results, err = store.Search(ctx, one, ports.SearchFilter{UserID: 101}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Fatalf("deleted file remains searchable: %#v", results)
	}
}
