package application

import (
	"context"
	"testing"

	contracts "go-cloud-storage/backend/pkg/contracts"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type searchVectorsFake struct {
	filter  ports.SearchFilter
	results []ports.SearchResult
}

func (s *searchVectorsFake) Upsert(context.Context, []domain.Chunk, [][]float32) error   { return nil }
func (s *searchVectorsFake) DeleteFileVersion(context.Context, int, string, int64) error { return nil }
func (s *searchVectorsFake) Search(_ context.Context, _ []float32, filter ports.SearchFilter, _ int) ([]ports.SearchResult, error) {
	s.filter = filter
	return s.results, nil
}

func TestSearchServiceAppliesTenantAndDropsStaleVersions(t *testing.T) {
	vectors := &searchVectorsFake{results: []ports.SearchResult{{Chunk: domain.Chunk{UserID: 7, FileID: "file", FileVersion: 1, Text: "match"}, Score: .9}}}
	service := &SearchService{Embedder: embedderFake{}, Vectors: vectors, Files: fileReaderFake{file: &contracts.FileMetadata{Id: "file", UserId: 7, ShareVersion: 1, OssObjectKey: "object"}}}
	results, err := service.Search(context.Background(), 7, "query", 5, []string{"text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	if vectors.filter.UserID != 7 || len(vectors.filter.MIMETypes) != 1 {
		t.Fatalf("search filter missing: %#v", vectors.filter)
	}
	if len(results) != 0 {
		t.Fatalf("stale vector was returned: %#v", results)
	}
}

func TestSearchServiceRejectsOversizedQuery(t *testing.T) {
	service := &SearchService{Embedder: embedderFake{}, Vectors: &searchVectorsFake{}, Files: fileReaderFake{}}
	query := make([]rune, 501)
	for i := range query {
		query[i] = 'a'
	}
	if _, err := service.Search(context.Background(), 1, string(query), 5, nil); err == nil {
		t.Fatal("expected oversized query rejection")
	}
}
