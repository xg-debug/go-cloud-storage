package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	contracts "go-cloud-storage/backend/pkg/contracts"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type summaryRepoFake struct {
	records map[string]*domain.DocumentSummary
	upserts int
}

func summaryKey(fileID string, version int64) string {
	return fileID + "#" + string(rune('0'+version))
}

func (r *summaryRepoFake) Find(_ context.Context, userID int, fileID string, fileVersion int64) (*domain.DocumentSummary, error) {
	rec, ok := r.records[summaryKey(fileID, fileVersion)]
	if !ok || rec.UserID != userID {
		return nil, ErrSummaryNotFound
	}
	copy := *rec
	return &copy, nil
}

func (r *summaryRepoFake) Upsert(_ context.Context, summary *domain.DocumentSummary) error {
	r.upserts++
	if r.records == nil {
		r.records = map[string]*domain.DocumentSummary{}
	}
	copy := *summary
	copy.UpdatedAt = time.Now()
	r.records[summaryKey(summary.FileID, summary.FileVersion)] = &copy
	return nil
}

type chunkReaderFake struct {
	chunks []domain.Chunk
}

func (r chunkReaderFake) ListFileVersionChunks(context.Context, int, string, int64, int) ([]domain.Chunk, error) {
	return r.chunks, nil
}

type textGenFake struct {
	output string
	calls  int
}

func (g *textGenFake) Generate(context.Context, ports.GenerationRequest) (string, error) {
	g.calls++
	return g.output, nil
}

func TestSummaryServiceUsesVersionedCacheAndSupportsForceRefresh(t *testing.T) {
	summaries := &summaryRepoFake{
		records: map[string]*domain.DocumentSummary{
			summaryKey("f1", 1): {
				ID: "s1", UserID: 7, FileID: "f1", FileVersion: 1,
				Summary: "缓存概述", KeyPoints: `["旧要点1","旧要点2"]`, Model: "qwen-plus", UpdatedAt: time.Now(),
			},
		},
	}
	docs := &documentRepoFake{
		latest: map[string]domain.Document{
			"f1": {FileID: "f1", FileVersion: 1, Status: domain.IndexReady},
		},
	}
	files := fileReaderFake{file: &contracts.FileMetadata{Id: "f1", UserId: 7, Name: "spec.md", FileExtension: "md", OssObjectKey: "k1", ShareVersion: 0}}
	gen := &textGenFake{output: "```json\n{\"summary\":\"新概述\",\"points\":[\"要点A\",\"要点B\",\"要点C\"],\"tags\":[\"#微服务\",\"架构设计\",\"微服务\",\"CloudBox\"],\"suggestedName\":\"CloudBox 微服务架构设计.txt\"}\n```"}
	svc := &SummaryService{
		Summaries: summaries,
		Documents: docs,
		Files:     files,
		Chunks:    chunkReaderFake{chunks: []domain.Chunk{{Index: 0, Heading: "总览", Text: "系统采用微服务与预签名直传。"}}},
		Generator: gen,
		Model:     "qwen-plus",
	}

	cached, err := svc.Summarize(context.Background(), 7, "f1", false)
	if err != nil {
		t.Fatal(err)
	}
	if !cached.Cached || cached.Summary != "缓存概述" || gen.calls != 0 || cached.Tags == nil || len(cached.Tags) != 0 || cached.SuggestedName != "" {
		t.Fatalf("expected legacy cache hit without LLM call and non-nil tags, got %+v calls=%d", cached, gen.calls)
	}

	refreshed, err := svc.Summarize(context.Background(), 7, "f1", true)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Cached || refreshed.Summary != "新概述" || len(refreshed.Points) != 3 || gen.calls != 1 || summaries.upserts != 1 {
		t.Fatalf("expected force refresh, got %+v calls=%d upserts=%d", refreshed, gen.calls, summaries.upserts)
	}
	if len(refreshed.Tags) != 3 || refreshed.Tags[0] != "微服务" || refreshed.Tags[1] != "架构设计" || refreshed.Tags[2] != "CloudBox" {
		t.Fatalf("expected cleaned/deduped tags, got %+v", refreshed.Tags)
	}
	if refreshed.SuggestedName != "CloudBox 微服务架构设计.md" {
		t.Fatalf("expected original .md extension preserved, got %q", refreshed.SuggestedName)
	}

	reCached, err := svc.Summarize(context.Background(), 7, "f1", false)
	if err != nil {
		t.Fatal(err)
	}
	if !reCached.Cached || gen.calls != 1 || len(reCached.Tags) != 3 || reCached.SuggestedName != "CloudBox 微服务架构设计.md" {
		t.Fatalf("expected cached tags and suggestedName without extra LLM call, got %+v calls=%d", reCached, gen.calls)
	}

	// File version increment (e.g. restored file) must not reuse old version cache.
	svc.Files = fileReaderFake{file: &contracts.FileMetadata{Id: "f1", UserId: 7, Name: "spec.md", FileExtension: "md", OssObjectKey: "k1", ShareVersion: 1}}
	if _, err := svc.Get(context.Background(), 7, "f1"); !errors.Is(err, ErrSummaryNotFound) {
		t.Fatalf("expected ErrSummaryNotFound for newer file version, got %v", err)
	}
}

func TestSummaryServiceRequiresIndexedDocument(t *testing.T) {
	svc := &SummaryService{
		Summaries: &summaryRepoFake{},
		Documents: &documentRepoFake{latest: map[string]domain.Document{"f1": {FileID: "f1", FileVersion: 1, Status: domain.IndexPending}}},
		Files:     fileReaderFake{file: &contracts.FileMetadata{Id: "f1", UserId: 7, Name: "guide.pdf", FileExtension: "pdf", OssObjectKey: "k1"}},
		Chunks:    chunkReaderFake{},
		Generator: &textGenFake{},
	}
	if _, err := svc.Summarize(context.Background(), 7, "f1", false); !errors.Is(err, ErrSummaryNotIndexed) {
		t.Fatalf("expected ErrSummaryNotIndexed, got %v", err)
	}
}

func TestBuildSummaryContextSamplesHeadMiddleTailAndParseFallback(t *testing.T) {
	longText := strings.Repeat("甲", 6000) + strings.Repeat("乙", 6000) + strings.Repeat("丙", 6000)
	ctx := buildSummaryContext([]domain.Chunk{{Page: 1, Text: longText}}, 1200)
	if !strings.Contains(ctx, "...（中间内容略）...") || !strings.Contains(ctx, "甲") || !strings.Contains(ctx, "丙") {
		t.Fatalf("expected head/mid/tail sampling, got %q", ctx)
	}

	summary, points, tags, suggestedName := parseSummaryOutput("一句话结论\n- 要点一\n2. 要点二\n", "note.md", "md")
	if summary != "一句话结论" || len(points) != 2 || points[0] != "要点一" || points[1] != "要点二" || len(tags) != 0 || suggestedName != "" {
		t.Fatalf("unexpected fallback parse result: summary=%q points=%+v tags=%+v suggestedName=%q", summary, points, tags, suggestedName)
	}
}

func TestCleanTagsAndSanitizeSuggestedName(t *testing.T) {
	tags := cleanTags([]string{"- #CloudBox", "＃存储", "cloudbox", "", "1. 微服务架构", "第五个超限标签", "第六个"}, 4)
	if len(tags) != 4 || tags[0] != "CloudBox" || tags[1] != "存储" || tags[2] != "微服务架构" || tags[3] != "第五个超限标签" {
		t.Fatalf("unexpected cleaned tags: %#v", tags)
	}

	if got := sanitizeSuggestedName(`《../foo/bar:baz?.doc》`, "raw.pdf", "pdf"); got != ".. foo bar baz.pdf" {
		t.Fatalf("unexpected sanitized name: %q", got)
	}
	if got := sanitizeSuggestedName("   ... ", "raw.pdf", "pdf"); got != "" {
		t.Fatalf("expected dot-only stem to be rejected, got %q", got)
	}
	if got := sanitizeSuggestedName("季度总结报告", "scan_001.docx", ""); got != "季度总结报告.docx" {
		t.Fatalf("expected fallback extension from original filename, got %q", got)
	}
	longStem := strings.Repeat("甲", 80) + ".txt"
	gotLong := sanitizeSuggestedName(longStem, "a.txt", "txt")
	if gotLong != strings.Repeat("甲", 60)+".txt" {
		t.Fatalf("expected 60-rune stem cap, got %q", gotLong)
	}
}
