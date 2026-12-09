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
	limit   int
	results []ports.SearchResult
}

func (s *searchVectorsFake) Upsert(context.Context, []domain.Chunk, [][]float32) error   { return nil }
func (s *searchVectorsFake) DeleteFileVersion(context.Context, int, string, int64) error { return nil }
func (s *searchVectorsFake) Search(_ context.Context, _ []float32, filter ports.SearchFilter, limit int) ([]ports.SearchResult, error) {
	s.filter = filter
	s.limit = limit
	return s.results, nil
}

type multiFileReaderFake struct {
	files map[string]*contracts.FileMetadata
}

func (f multiFileReaderFake) Get(_ context.Context, userID int, fileID string) (*contracts.FileMetadata, error) {
	file, ok := f.files[fileID]
	if !ok || file.UserId != userID {
		return nil, ports.ErrFileNotFound
	}
	return file, nil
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
	if vectors.limit < 40 {
		t.Fatalf("expected oversampled fetch limit, got %d", vectors.limit)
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

func TestSearchServiceFiltersByMinScoreAggregatesAndRefreshesFileName(t *testing.T) {
	vectors := &searchVectorsFake{
		results: []ports.SearchResult{
			{Chunk: domain.Chunk{UserID: 7, FileID: "f1", FileVersion: 1, FileName: "old-name.pdf", MIMEType: MIMEPDF, Page: 2, Text: "hit 1"}, Score: 0.91},
			{Chunk: domain.Chunk{UserID: 7, FileID: "f1", FileVersion: 1, FileName: "old-name.pdf", MIMEType: MIMEPDF, Page: 5, Text: "hit 2"}, Score: 0.84},
			{Chunk: domain.Chunk{UserID: 7, FileID: "f2", FileVersion: 1, FileName: "report.docx", MIMEType: MIMEDOCX, Heading: "结论", Text: "hit 3"}, Score: 0.72},
			{Chunk: domain.Chunk{UserID: 7, FileID: "f3", FileVersion: 1, FileName: "noise.txt", MIMEType: MIMETextPlain, Text: "low score"}, Score: 0.25},
		},
	}
	files := multiFileReaderFake{
		files: map[string]*contracts.FileMetadata{
			"f1": {Id: "f1", UserId: 7, Name: "renamed-guide.pdf", FileExtension: "pdf", OssObjectKey: "k1"},
			"f2": {Id: "f2", UserId: 7, Name: "report.docx", FileExtension: "docx", OssObjectKey: "k2"},
			"f3": {Id: "f3", UserId: 7, Name: "noise.txt", FileExtension: "txt", OssObjectKey: "k3"},
		},
	}
	service := &SearchService{Embedder: embedderFake{}, Vectors: vectors, Files: files, MinScore: 0.35}
	results, err := service.Search(context.Background(), 7, "上传方案", 5, []string{MIMEPDF, MIMEDOCX})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 aggregated files, got %d: %+v", len(results), results)
	}
	if results[0].Chunk.FileName != "renamed-guide.pdf" || results[0].MatchCount != 2 || len(results[0].Matches) != 2 {
		t.Fatalf("expected refreshed name and 2 aggregated matches, got %+v", results[0])
	}
	if results[0].Matches[1].Page != 5 || results[1].Chunk.FileID != "f2" {
		t.Fatalf("unexpected match ordering/details: %+v", results)
	}
}

type groupedSearchVectorsFake struct {
	searchVectorsFake
	groupedCalled bool
	groupLimit    int
	groupSize     int
}

func (g *groupedSearchVectorsFake) SearchGrouped(_ context.Context, _ []float32, filter ports.SearchFilter, limit, groupSize int) ([]ports.SearchResult, error) {
	g.groupedCalled = true
	g.filter = filter
	g.groupLimit = limit
	g.groupSize = groupSize
	return g.results, nil
}

func TestSearchServicePrefersChineseForChineseQueryUsesGroupedSearchAndDropsWeakTail(t *testing.T) {
	vectors := &groupedSearchVectorsFake{
		searchVectorsFake: searchVectorsFake{
			results: []ports.SearchResult{
				// Bilingual PDF: English page has slightly higher raw cosine (0.68) than Chinese page (0.64),
				// but lexical + language reranking should lift Chinese page above English page.
				{Chunk: domain.Chunk{UserID: 7, FileID: "f1", FileVersion: 1, FileName: "framework.pdf", MIMEType: MIMEPDF, Page: 67, Text: "AI Safety Governance Framework systemic security risks."}, Score: 0.68},
				{Chunk: domain.Chunk{UserID: 7, FileID: "f1", FileVersion: 1, FileName: "framework.pdf", MIMEType: MIMEPDF, Page: 12, Text: "人工智能引入新的系统性安全脆弱点，需要加强关键基础设施防护。"}, Score: 0.64},
				{Chunk: domain.Chunk{UserID: 7, FileID: "f2", FileVersion: 1, FileName: "weak.txt", MIMEType: MIMETextPlain, Text: "这是一份几乎无关的日常备忘录。"}, Score: 0.46},
			},
		},
	}
	files := multiFileReaderFake{
		files: map[string]*contracts.FileMetadata{
			"f1": {Id: "f1", UserId: 7, Name: "framework.pdf", FileExtension: "pdf", OssObjectKey: "k1"},
			"f2": {Id: "f2", UserId: 7, Name: "weak.txt", FileExtension: "txt", OssObjectKey: "k2"},
		},
	}
	service := &SearchService{Embedder: embedderFake{}, Vectors: vectors, Files: files, MinScore: 0.45}
	results, err := service.Search(context.Background(), 7, "人工智能引入新的系统性安全脆弱点", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !vectors.groupedCalled || vectors.groupSize != 6 {
		t.Fatalf("expected grouped vector search to be used, got called=%v size=%d", vectors.groupedCalled, vectors.groupSize)
	}
	if len(results) != 1 || results[0].Chunk.Page != 12 {
		t.Fatalf("expected Chinese page 12 first and weak tail dropped, got %+v", results)
	}
}

type countingEmbedderFake struct {
	calls int
}

func (e *countingEmbedderFake) Embed(_ context.Context, texts []string) ([][]float32, error) {
	e.calls++
	return make([][]float32, len(texts)), nil
}

type folderFileListerFake struct {
	called     bool
	folderID   string
	extensions []string
	ids        []string
	err        error
}

func (f *folderFileListerFake) ListSubtreeFileIDs(_ context.Context, _ int, folderID string, extensions []string, _ int) ([]string, error) {
	f.called = true
	f.folderID = folderID
	f.extensions = extensions
	return f.ids, f.err
}

func TestSearchWithOptionsMapsExtensionsAndHandlesIntersection(t *testing.T) {
	embedder := &countingEmbedderFake{}
	vectors := &searchVectorsFake{}
	service := &SearchService{Embedder: embedder, Vectors: vectors, Files: fileReaderFake{}}

	if _, err := service.SearchWithOptions(context.Background(), 7, "协议", 5, SearchOptions{Extensions: []string{"pdf", ".md"}}); err != nil {
		t.Fatal(err)
	}
	if len(vectors.filter.MIMETypes) != 2 || vectors.filter.MIMETypes[0] != MIMEPDF || vectors.filter.MIMETypes[1] != MIMETextMarkdown {
		t.Fatalf("expected mapped MIME types [pdf, md], got %#v", vectors.filter.MIMETypes)
	}

	embedder.calls = 0
	disjoint, err := service.SearchWithOptions(context.Background(), 7, "协议", 5, SearchOptions{
		MIMETypes:  []string{MIMEPDF},
		Extensions: []string{"txt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(disjoint) != 0 || embedder.calls != 0 {
		t.Fatalf("expected disjoint scope to short-circuit without embedding, got results=%d calls=%d", len(disjoint), embedder.calls)
	}

	if _, err := service.SearchWithOptions(context.Background(), 7, "协议", 5, SearchOptions{Extensions: []string{"exe"}}); err == nil {
		t.Fatal("expected unsupported extension to fail")
	}
}

func TestSearchWithOptionsFiltersByFolderSubtreeAndShortCircuitsEmptyFolder(t *testing.T) {
	embedder := &countingEmbedderFake{}
	vectors := &searchVectorsFake{
		results: []ports.SearchResult{
			{Chunk: domain.Chunk{UserID: 7, FileID: "f-in", FileVersion: 1, FileName: "inside.md", MIMEType: MIMETextMarkdown, Text: "inside match"}, Score: 0.85},
			{Chunk: domain.Chunk{UserID: 7, FileID: "f-out", FileVersion: 1, FileName: "outside.md", MIMEType: MIMETextMarkdown, Text: "outside match"}, Score: 0.92},
		},
	}
	files := multiFileReaderFake{
		files: map[string]*contracts.FileMetadata{
			"f-in":  {Id: "f-in", UserId: 7, Name: "inside.md", FileExtension: "md", OssObjectKey: "k1"},
			"f-out": {Id: "f-out", UserId: 7, Name: "outside.md", FileExtension: "md", OssObjectKey: "k2"},
		},
	}
	lister := &folderFileListerFake{ids: []string{"f-in"}}
	service := &SearchService{Embedder: embedder, Vectors: vectors, Files: files, FolderFiles: lister}

	results, err := service.SearchWithOptions(context.Background(), 7, "match", 5, SearchOptions{
		Extensions: []string{"md"},
		FolderID:   "folder-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !lister.called || lister.folderID != "folder-1" {
		t.Fatalf("expected folder lister to be called, got %+v", lister)
	}
	if len(lister.extensions) != 2 || lister.extensions[0] != "md" || lister.extensions[1] != "markdown" {
		t.Fatalf("expected markdown extensions [md, markdown], got %#v", lister.extensions)
	}
	if len(vectors.filter.FileIDs) != 1 || vectors.filter.FileIDs[0] != "f-in" {
		t.Fatalf("expected FileIDs filter [f-in], got %#v", vectors.filter.FileIDs)
	}
	if len(results) != 1 || results[0].Chunk.FileID != "f-in" {
		t.Fatalf("expected only folder result f-in, got %+v", results)
	}

	embedder.calls = 0
	emptyLister := &folderFileListerFake{ids: nil}
	service.FolderFiles = emptyLister
	emptyResults, err := service.SearchWithOptions(context.Background(), 7, "match", 5, SearchOptions{FolderID: "empty-folder"})
	if err != nil {
		t.Fatal(err)
	}
	if len(emptyResults) != 0 || embedder.calls != 0 {
		t.Fatalf("expected empty folder to short-circuit without embedding, got results=%d calls=%d", len(emptyResults), embedder.calls)
	}
}
