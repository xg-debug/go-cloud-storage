package vector

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	contracts "go-cloud-storage/backend/pkg/contracts"
	eventing "go-cloud-storage/backend/pkg/platform/eventing"
	eventports "go-cloud-storage/backend/pkg/ports"
	embedding "go-cloud-storage/backend/services/ai-service/internal/adapters/embedding"
	messaging "go-cloud-storage/backend/services/ai-service/internal/adapters/messaging"
	parser "go-cloud-storage/backend/services/ai-service/internal/adapters/parser"
	repository "go-cloud-storage/backend/services/ai-service/internal/adapters/repository"
	application "go-cloud-storage/backend/services/ai-service/internal/application"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	aiports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type pipelineFileReader struct{ file *contracts.FileMetadata }

func (f pipelineFileReader) Get(_ context.Context, userID int, fileID string) (*contracts.FileMetadata, error) {
	if f.file == nil || f.file.UserId != userID || f.file.Id != fileID {
		return nil, aiports.ErrFileNotFound
	}
	copy := *f.file
	return &copy, nil
}

type pipelineObjectReader struct{ content string }

func (r pipelineObjectReader) DownloadFile(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(r.content)), nil
}

func TestUploadedEventToSemanticSearchIntegration(t *testing.T) {
	dsn := os.Getenv("GCS_AI_PIPELINE_MYSQL_DSN")
	rabbitURL := os.Getenv("GCS_AI_PIPELINE_RABBITMQ_URL")
	qdrantURL := os.Getenv("GCS_QDRANT_INTEGRATION_URL")
	if dsn == "" || rabbitURL == "" || qdrantURL == "" || os.Getenv("GCS_AI_API_KEY") == "" {
		t.Skip("set pipeline MySQL, RabbitMQ, Qdrant and embedding variables to run the integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err = db.AutoMigrate(&domain.Document{}, &eventing.Inbox{}, &eventing.Outbox{}); err != nil {
		t.Fatal(err)
	}

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	fileID := "pipeline-" + suffix
	eventID := "event-" + suffix
	collection := "cloudbox_pipeline_" + suffix
	defer func() {
		_ = db.Where("file_id = ?", fileID).Delete(&domain.Document{}).Error
		_ = db.Where("id = ?", eventID).Delete(&eventing.Inbox{}).Error
		_ = db.Where("id = ?", eventID).Delete(&eventing.Outbox{}).Error
	}()

	dimensions := envPositiveInt(t, "GCS_AI_EMBEDDING_DIMENSIONS", 1024)
	batchSize := envPositiveInt(t, "GCS_AI_EMBEDDING_BATCH_SIZE", 20)
	embedder, err := embedding.NewOpenAICompatible(os.Getenv("GCS_AI_BASE_URL"), os.Getenv("GCS_AI_API_KEY"), os.Getenv("GCS_AI_EMBEDDING_MODEL"), dimensions, batchSize)
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := NewQdrant(qdrantURL, os.Getenv("GCS_QDRANT_API_KEY"), collection, dimensions)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		status, cleanupErr := vectors.do(context.Background(), http.MethodDelete, vectors.collectionPath(), nil, nil)
		if cleanupErr != nil || status/100 != 2 {
			t.Errorf("cleanup pipeline collection: status=%d error=%v", status, cleanupErr)
		}
	}()
	if err = vectors.EnsureCollection(ctx); err != nil {
		t.Fatal(err)
	}

	file := &contracts.FileMetadata{Id: fileID, UserId: 7001, Name: "架构说明.txt", Size: 96, FileExtension: "txt", OssObjectKey: "integration/" + fileID, FileHash: strings.Repeat("a", 64)}
	files := pipelineFileReader{file: file}
	event := eventports.Event{ID: eventID, Type: "file.uploaded.v1", AggregateID: fileID, UserID: file.UserId, OccurredAt: time.Now(), Data: map[string]any{"fileId": fileID, "fileName": file.Name, "objectKey": file.OssObjectKey, "size": file.Size}}
	if err = eventing.Enqueue(db, event); err != nil {
		t.Fatal(err)
	}
	pipelineCtx, stopPipeline := context.WithCancel(ctx)
	defer stopPipeline()
	go eventing.Consume(pipelineCtx, rabbitURL, "cloudbox.ai", messaging.FileEventHandler(db, files))
	go eventing.Relay(pipelineCtx, db, rabbitURL)

	documents := repository.NewDocumentRepository(db)
	var document *domain.Document
	if err = waitFor(ctx, func() (bool, error) {
		var lookupErr error
		document, lookupErr = documents.Latest(ctx, file.UserId, fileID)
		if errors.Is(lookupErr, repository.ErrNotFound) {
			return false, nil
		}
		return lookupErr == nil, lookupErr
	}); err != nil {
		t.Fatal("uploaded event did not reach AI inbox:", err)
	}
	var outbox eventing.Outbox
	if err = db.First(&outbox, "id = ?", eventID).Error; err != nil || outbox.DeliveredAt == nil {
		t.Fatalf("outbox not confirmed: delivered=%v error=%v", outbox.DeliveredAt, err)
	}
	if document.Status != domain.IndexPending {
		t.Fatalf("document status=%s", document.Status)
	}

	processor := &application.IndexProcessor{Documents: documents, Files: files, Storage: pipelineObjectReader{content: "浏览器使用预签名地址直接上传对象，AI Worker 在上传完成事件后异步建立语义索引。"}, TextParser: parser.PlainText{}, Embedder: embedder, Vectors: vectors, Lease: time.Minute, MaxAttempts: 3, ParserVersion: "plaintext-v1", EmbeddingModel: os.Getenv("GCS_AI_EMBEDDING_MODEL")}
	worked, err := processor.ProcessOne(ctx)
	if err != nil || !worked {
		t.Fatalf("index process worked=%v error=%v", worked, err)
	}
	document, err = documents.Latest(ctx, file.UserId, fileID)
	if err != nil || document.Status != domain.IndexReady || document.ChunkCount < 1 {
		t.Fatalf("indexed document=%+v error=%v", document, err)
	}

	search := &application.SearchService{Embedder: embedder, Vectors: vectors, Files: files}
	results, err := search.Search(ctx, file.UserId, "上传完成后什么时候生成 AI 索引", 5, []string{"text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 || results[0].Chunk.FileID != fileID {
		t.Fatalf("semantic search did not return uploaded file: %#v", results)
	}
}

func envPositiveInt(t *testing.T, name string, fallback int) int {
	t.Helper()
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 {
		t.Fatalf("invalid %s", name)
	}
	return parsed
}

func waitFor(ctx context.Context, check func() (bool, error)) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		ok, err := check()
		if err != nil || ok {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

var _ application.FileReader = pipelineFileReader{}
var _ application.ObjectReader = pipelineObjectReader{}
