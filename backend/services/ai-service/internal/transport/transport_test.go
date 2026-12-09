package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	contracts "go-cloud-storage/backend/pkg/contracts"
	application "go-cloud-storage/backend/services/ai-service/internal/application"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type transportEmbedder struct{}

func (transportEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	return make([][]float32, len(texts)), nil
}

type transportVectorStore struct{ results []ports.SearchResult }

func (v transportVectorStore) Upsert(context.Context, []domain.Chunk, [][]float32) error   { return nil }
func (v transportVectorStore) DeleteFileVersion(context.Context, int, string, int64) error { return nil }
func (v transportVectorStore) Search(context.Context, []float32, ports.SearchFilter, int) ([]ports.SearchResult, error) {
	return v.results, nil
}

type transportFileClient struct {
	file       *contracts.FileMetadata
	list       []contracts.FileMetadata
	subtreeIDs []string
}

func (f transportFileClient) Get(context.Context, int, string) (*contracts.FileMetadata, error) {
	if f.file == nil {
		return nil, ports.ErrFileNotFound
	}
	return f.file, nil
}
func (f transportFileClient) ListByExtensions(context.Context, int, []string, int, int) ([]contracts.FileMetadata, error) {
	return f.list, nil
}
func (f transportFileClient) ListSubtreeFileIDs(context.Context, int, string, []string, int) ([]string, error) {
	return f.subtreeIDs, nil
}

type transportDocRepo struct {
	doc    *domain.Document
	err    error
	queued []*domain.Document
}

func (r *transportDocRepo) Latest(context.Context, int, string) (*domain.Document, error) {
	return r.doc, r.err
}
func (r *transportDocRepo) LatestByFileIDs(context.Context, int, []string) (map[string]domain.Document, error) {
	return map[string]domain.Document{}, nil
}
func (r *transportDocRepo) Queue(_ context.Context, doc *domain.Document) error {
	r.queued = append(r.queued, doc)
	return nil
}

type transportSummaryRepo struct {
	record *domain.DocumentSummary
}

func (r *transportSummaryRepo) Find(_ context.Context, userID int, fileID string, fileVersion int64) (*domain.DocumentSummary, error) {
	if r.record == nil || r.record.UserID != userID || r.record.FileID != fileID || r.record.FileVersion != fileVersion {
		return nil, application.ErrSummaryNotFound
	}
	copy := *r.record
	return &copy, nil
}
func (r *transportSummaryRepo) Upsert(_ context.Context, summary *domain.DocumentSummary) error {
	copy := *summary
	copy.UpdatedAt = time.Now()
	r.record = &copy
	return nil
}

type transportChunkReader struct {
	chunks []domain.Chunk
}

func (c transportChunkReader) ListFileVersionChunks(context.Context, int, string, int64, int) ([]domain.Chunk, error) {
	return c.chunks, nil
}

type transportTextGen struct{}

func (transportTextGen) Generate(context.Context, ports.GenerationRequest) (string, error) {
	return `{"summary":"测试摘要","points":["要点1","要点2"],"tags":["架构","云盘"],"suggestedName":"架构设计文档.pdf"}`, nil
}

func withUserID(userID int) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("userId", userID)
		c.Next()
	}
}

func TestSearchControllerReturnsAggregatedMatches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(withUserID(7))
	ctrl := &SearchController{
		Service: &application.SearchService{
			Embedder: transportEmbedder{},
			Vectors: transportVectorStore{
				results: []ports.SearchResult{
					{Chunk: domain.Chunk{UserID: 7, FileID: "f1", FileVersion: 1, FileName: "old.pdf", MIMEType: application.MIMEPDF, Page: 3, Text: "snippet 1"}, Score: 0.9},
					{Chunk: domain.Chunk{UserID: 7, FileID: "f1", FileVersion: 1, FileName: "old.pdf", MIMEType: application.MIMEPDF, Page: 4, Text: "snippet 2"}, Score: 0.8},
				},
			},
			Files: transportFileClient{file: &contracts.FileMetadata{Id: "f1", UserId: 7, Name: "new.pdf", FileExtension: "pdf", OssObjectKey: "k1"}},
		},
	}
	engine.POST("/ai/search", ctrl.Search)

	req := httptest.NewRequest(http.MethodPost, "/ai/search", bytes.NewBufferString(`{"query":"上传","limit":5}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Total int `json:"total"`
			Items []struct {
				FileName   string `json:"fileName"`
				MatchCount int    `json:"matchCount"`
				Matches    []struct {
					Page int    `json:"page"`
					Text string `json:"text"`
				} `json:"matches"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.Total != 1 || len(resp.Data.Items) != 1 || resp.Data.Items[0].FileName != "new.pdf" || resp.Data.Items[0].MatchCount != 2 || len(resp.Data.Items[0].Matches) != 2 {
		t.Fatalf("unexpected search response: %+v", resp)
	}
}

func TestSearchControllerSupportsExtensionsAndFolderScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(withUserID(7))
	ctrl := &SearchController{
		Service: &application.SearchService{
			Embedder: transportEmbedder{},
			Vectors: transportVectorStore{
				results: []ports.SearchResult{
					{Chunk: domain.Chunk{UserID: 7, FileID: "f1", FileVersion: 1, FileName: "doc.pdf", MIMEType: application.MIMEPDF, Page: 1, Text: "scoped hit"}, Score: 0.88},
				},
			},
			Files: transportFileClient{
				file:       &contracts.FileMetadata{Id: "f1", UserId: 7, Name: "doc.pdf", FileExtension: "pdf", OssObjectKey: "k1"},
				subtreeIDs: []string{"f1"},
			},
		},
	}
	engine.POST("/ai/search", ctrl.Search)

	okReq := httptest.NewRequest(http.MethodPost, "/ai/search", bytes.NewBufferString(`{"query":"上传","limit":5,"extensions":["pdf"],"folderId":"folder-1"}`))
	okReq.Header.Set("Content-Type", "application/json")
	okRec := httptest.NewRecorder()
	engine.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK || !bytes.Contains(okRec.Body.Bytes(), []byte(`"doc.pdf"`)) {
		t.Fatalf("expected scoped search success, got http=%d body=%s", okRec.Code, okRec.Body.String())
	}

	badReq := httptest.NewRequest(http.MethodPost, "/ai/search", bytes.NewBufferString(`{"query":"上传","extensions":["exe"]}`))
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	engine.ServeHTTP(badRec, badReq)
	var badResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(badRec.Body.Bytes(), &badResp); err != nil {
		t.Fatal(err)
	}
	if badRec.Code != http.StatusOK || badResp.Code != http.StatusBadRequest {
		t.Fatalf("expected business code 400 for invalid extension, got http=%d body=%s", badRec.Code, badRec.Body.String())
	}
}

func TestDocumentControllerStatusAndBackfill(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(withUserID(7))
	repo := &transportDocRepo{
		doc: &domain.Document{FileID: "f1", FileVersion: 1, Status: domain.IndexFailed, LastErrorCode: "empty_document", UpdatedAt: time.Now()},
	}
	files := transportFileClient{
		list: []contracts.FileMetadata{{Id: "f2", UserId: 7, Name: "guide.pdf", FileExtension: "pdf", OssObjectKey: "k2"}},
	}
	ctrl := &DocumentController{Service: &application.DocumentService{Documents: repo, Files: files, FileList: files}}
	engine.GET("/ai/files/:fileId/status", ctrl.Status)
	engine.POST("/ai/reindex-missing", ctrl.Backfill)

	statusReq := httptest.NewRequest(http.MethodGet, "/ai/files/f1/status", nil)
	statusRec := httptest.NewRecorder()
	engine.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("status code = %d body=%s", statusRec.Code, statusRec.Body.String())
	}
	var statusResp struct {
		Data struct {
			ErrorCode string `json:"errorCode"`
			Retryable bool   `json:"retryable"`
		} `json:"data"`
	}
	if err := json.Unmarshal(statusRec.Body.Bytes(), &statusResp); err != nil {
		t.Fatal(err)
	}
	if statusResp.Data.ErrorCode != "empty_document" || statusResp.Data.Retryable {
		t.Fatalf("expected non-retryable empty_document status, got %+v", statusResp.Data)
	}

	backfillReq := httptest.NewRequest(http.MethodPost, "/ai/reindex-missing", nil)
	backfillRec := httptest.NewRecorder()
	engine.ServeHTTP(backfillRec, backfillReq)
	if backfillRec.Code != http.StatusOK {
		t.Fatalf("backfill code = %d body=%s", backfillRec.Code, backfillRec.Body.String())
	}
	var backfillResp struct {
		Data application.BackfillSummary `json:"data"`
	}
	if err := json.Unmarshal(backfillRec.Body.Bytes(), &backfillResp); err != nil {
		t.Fatal(err)
	}
	if backfillResp.Data.Scanned != 1 || backfillResp.Data.Queued != 1 {
		t.Fatalf("unexpected backfill summary: %+v", backfillResp.Data)
	}
}

func TestSummaryControllerGetAndGenerate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(withUserID(7))

	docRepo := &transportDocRepo{
		doc: &domain.Document{FileID: "f1", FileVersion: 1, Status: domain.IndexReady},
	}
	files := transportFileClient{
		file: &contracts.FileMetadata{Id: "f1", UserId: 7, Name: "report.pdf", FileExtension: "pdf", OssObjectKey: "k1"},
	}
	ctrl := &SummaryController{
		Service: &application.SummaryService{
			Summaries: &transportSummaryRepo{},
			Documents: docRepo,
			Files:     files,
			Chunks:    transportChunkReader{chunks: []domain.Chunk{{Index: 0, Page: 1, Text: "摘要测试正文"}}},
			Generator: transportTextGen{},
			Model:     "qwen-plus",
		},
	}
	engine.GET("/ai/files/:fileId/summary", ctrl.Get)
	engine.POST("/ai/files/:fileId/summary", ctrl.Generate)

	decodeCode := func(rec *httptest.ResponseRecorder) int {
		t.Helper()
		var body struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Code
	}

	getMissing := httptest.NewRecorder()
	engine.ServeHTTP(getMissing, httptest.NewRequest(http.MethodGet, "/ai/files/f1/summary", nil))
	if getMissing.Code != http.StatusOK || decodeCode(getMissing) != http.StatusNotFound {
		t.Fatalf("expected business code 404 before summary exists, got http=%d body=%s", getMissing.Code, getMissing.Body.String())
	}

	genRec := httptest.NewRecorder()
	engine.ServeHTTP(genRec, httptest.NewRequest(http.MethodPost, "/ai/files/f1/summary", nil))
	if genRec.Code != http.StatusOK || decodeCode(genRec) != http.StatusOK ||
		!bytes.Contains(genRec.Body.Bytes(), []byte(`"tags":["架构","云盘"]`)) ||
		!bytes.Contains(genRec.Body.Bytes(), []byte(`"suggestedName":"架构设计文档.pdf"`)) {
		t.Fatalf("generate http=%d body=%s", genRec.Code, genRec.Body.String())
	}

	getCached := httptest.NewRecorder()
	engine.ServeHTTP(getCached, httptest.NewRequest(http.MethodGet, "/ai/files/f1/summary", nil))
	if getCached.Code != http.StatusOK || decodeCode(getCached) != http.StatusOK ||
		!bytes.Contains(getCached.Body.Bytes(), []byte(`"cached":true`)) ||
		!bytes.Contains(getCached.Body.Bytes(), []byte(`"tags":["架构","云盘"]`)) ||
		!bytes.Contains(getCached.Body.Bytes(), []byte(`"suggestedName":"架构设计文档.pdf"`)) {
		t.Fatalf("expected cached summary 200, got %d %s", getCached.Code, getCached.Body.String())
	}

	docRepo.doc.Status = domain.IndexPending
	notReadyRec := httptest.NewRecorder()
	reqForce := httptest.NewRequest(http.MethodPost, "/ai/files/f1/summary", bytes.NewBufferString(`{"force":true}`))
	reqForce.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(notReadyRec, reqForce)
	if notReadyRec.Code != http.StatusOK || decodeCode(notReadyRec) != http.StatusConflict {
		t.Fatalf("expected business code 409 when file is not indexed, got http=%d body=%s", notReadyRec.Code, notReadyRec.Body.String())
	}

	ctrl.Service.Files = transportFileClient{file: &contracts.FileMetadata{Id: "img1", UserId: 7, Name: "a.png", FileExtension: "png", OssObjectKey: "k2"}}
	unsupportedRec := httptest.NewRecorder()
	engine.ServeHTTP(unsupportedRec, httptest.NewRequest(http.MethodPost, "/ai/files/img1/summary", nil))
	if unsupportedRec.Code != http.StatusOK || decodeCode(unsupportedRec) != http.StatusBadRequest {
		t.Fatalf("expected business code 400 for unsupported file, got http=%d body=%s", unsupportedRec.Code, unsupportedRec.Body.String())
	}
}
