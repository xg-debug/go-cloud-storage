package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	authrpc "go-cloud-storage/backend/pkg/auth"
	"go-cloud-storage/backend/pkg/config"
	contracts "go-cloud-storage/backend/pkg/contracts"
	middleware "go-cloud-storage/backend/pkg/httpmiddleware"
	"go-cloud-storage/backend/pkg/logger"
	eventing "go-cloud-storage/backend/pkg/platform/eventing"
	mysql "go-cloud-storage/backend/pkg/platform/mysql"
	rpc "go-cloud-storage/backend/pkg/rpc"
	"go-cloud-storage/backend/pkg/server"
	"go-cloud-storage/backend/pkg/storagehttp"
	embedding "go-cloud-storage/backend/services/ai-service/internal/adapters/embedding"
	fileclient "go-cloud-storage/backend/services/ai-service/internal/adapters/fileclient"
	messaging "go-cloud-storage/backend/services/ai-service/internal/adapters/messaging"
	parser "go-cloud-storage/backend/services/ai-service/internal/adapters/parser"
	repository "go-cloud-storage/backend/services/ai-service/internal/adapters/repository"
	vector "go-cloud-storage/backend/services/ai-service/internal/adapters/vector"
	application "go-cloud-storage/backend/services/ai-service/internal/application"
	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	aiports "go-cloud-storage/backend/services/ai-service/internal/ports"
	transport "go-cloud-storage/backend/services/ai-service/internal/transport"
)

func APIMain() {
	if err := runAPI(); err != nil {
		slog.Error("service stopped", "service", "ai-api", "error", err)
		os.Exit(1)
	}
}

func WorkerMain() {
	if err := runWorker(); err != nil {
		slog.Error("service stopped", "service", "ai-worker", "error", err)
		os.Exit(1)
	}
}

func runAPI() error {
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	logger.Init(cfg.Server.Env)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, closeDB, err := openDatabase(cfg)
	if err != nil {
		return err
	}
	defer closeDB()
	token, err := serviceToken()
	if err != nil {
		return err
	}
	auth, err := rpc.NewClient(os.Getenv("GCS_AUTH_URL"), token)
	if err != nil {
		return err
	}
	files, err := fileClient(token)
	if err != nil {
		return err
	}
	dimensions, err := positiveEnvInt("GCS_AI_EMBEDDING_DIMENSIONS", 1024)
	if err != nil {
		return err
	}
	embedder, _, err := embeddingProvider(cfg.Server.Env, dimensions)
	if err != nil {
		return err
	}
	vectors, err := vectorStore(dimensions)
	if err != nil {
		return err
	}
	search := &application.SearchService{Embedder: embedder, Vectors: vectors, Files: files}
	handler, err := apiHandler(cfg, auth, files, repository.NewDocumentRepository(db), search)
	if err != nil {
		return err
	}
	return server.Run(ctx, fmt.Sprintf(":%d", cfg.Server.Port), handler)
}

func runWorker() error {
	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	logger.Init(cfg.Server.Env)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, closeDB, err := openDatabase(cfg)
	if err != nil {
		return err
	}
	defer closeDB()
	token, err := serviceToken()
	if err != nil {
		return err
	}
	files, err := fileClient(token)
	if err != nil {
		return err
	}
	storage, err := storagehttp.NewClient(cfg.StorageService.URL, cfg.StorageService.Token)
	if err != nil {
		return err
	}
	dimensions, err := positiveEnvInt("GCS_AI_EMBEDDING_DIMENSIONS", 1024)
	if err != nil {
		return err
	}
	embedder, embeddingModel, err := embeddingProvider(cfg.Server.Env, dimensions)
	if err != nil {
		return err
	}
	vectors, err := vectorStore(dimensions)
	if err != nil {
		return err
	}
	setupCtx, cancelSetup := context.WithTimeout(ctx, 30*time.Second)
	err = vectors.EnsureCollection(setupCtx)
	cancelSetup()
	if err != nil {
		return err
	}
	processor := &application.IndexProcessor{
		Documents: repository.NewDocumentRepository(db), Files: files, Storage: storage,
		TextParser: parser.PlainText{}, Embedder: embedder, Vectors: vectors,
		Lease: 5 * time.Minute, MaxAttempts: 5, ParserVersion: "plaintext-v1", EmbeddingModel: embeddingModel,
	}
	if cfg.RabbitMQ.URL == "" {
		return fmt.Errorf("RabbitMQ URL required")
	}
	go eventing.Consume(ctx, cfg.RabbitMQ.URL, "cloudbox.ai", messaging.FileEventHandler(db, files))
	go eventing.Relay(ctx, db, cfg.RabbitMQ.URL)
	go runIndexer(ctx, processor)
	port, err := listenPort(8090)
	if err != nil {
		return err
	}
	return server.Run(ctx, fmt.Sprintf(":%d", port), healthHandler("worker"))
}

func openDatabase(cfg *config.Config) (*gorm.DB, func(), error) {
	if err := mysql.InitDB(&cfg.Database); err != nil {
		return nil, func() {}, err
	}
	closeDB := func() { mysql.Close() }
	db := mysql.GormDB
	if os.Getenv("GCS_AUTO_MIGRATE") == "true" {
		if err := db.AutoMigrate(&domain.Document{}, &eventing.Inbox{}, &eventing.Outbox{}); err != nil {
			closeDB()
			return nil, func() {}, err
		}
	}
	return db, closeDB, nil
}

func serviceToken() (string, error) {
	token := os.Getenv("GCS_SERVICE_TOKEN")
	if len(token) < 32 {
		return "", fmt.Errorf("GCS_SERVICE_TOKEN requires at least 32 bytes")
	}
	return token, nil
}

func fileClient(token string) (*fileclient.Client, error) {
	fileRPC, err := rpc.NewClient(os.Getenv("GCS_FILE_URL"), token)
	if err != nil {
		return nil, err
	}
	return &fileclient.Client{RPC: fileRPC}, nil
}

func runIndexer(ctx context.Context, processor *application.IndexProcessor) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		for range 8 {
			worked, err := processor.ProcessOne(ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("AI indexing attempt failed", "error", err)
			}
			if !worked || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func positiveEnvInt(name string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	number, err := strconv.Atoi(value)
	if err != nil || number < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return number, nil
}

func apiHandler(cfg *config.Config, auth *rpc.Client, files *fileclient.Client, documents *repository.DocumentRepository, search *application.SearchService) (http.Handler, error) {
	engine := gin.New()
	engine.Use(gin.Recovery(), middleware.RequestIDMiddleware())
	if err := engine.SetTrustedProxies(cfg.Server.TrustedProxies); err != nil {
		return nil, err
	}
	engine.Use(cors.New(cors.Config{AllowOrigins: cfg.Server.AllowedOrigins, AllowMethods: []string{"GET", "POST", "OPTIONS"}, AllowHeaders: []string{"Origin", "Content-Type", "Authorization", "X-CSRF-Token"}, AllowCredentials: true, MaxAge: 12 * time.Hour}))
	engine.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	engine.HEAD("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	middleware.InitRateLimiter(cfg.Security.RateLimitRPS, cfg.Security.RateLimitRPS*2)
	var ensure func(context.Context, contracts.Identity) error
	authenticate := authrpc.Authenticate(auth, ensure)
	controller := &transport.DocumentController{Service: &application.DocumentService{Documents: documents, Files: files}}
	searchController := &transport.SearchController{Service: search}
	ai := engine.Group("/ai")
	ai.Use(authenticate, middleware.CSRFMiddleware(), middleware.RateLimitMiddleware())
	ai.GET("/files/:fileId/status", controller.Status)
	ai.POST("/files/:fileId/reindex", controller.Reindex)
	ai.POST("/search", searchController.Search)
	return engine, nil
}

func embeddingProvider(environment string, dimensions int) (aiports.Embedder, string, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("GCS_AI_EMBEDDING_PROVIDER")))
	if provider == "" {
		provider = "deterministic"
	}
	switch provider {
	case "deterministic":
		production := strings.EqualFold(environment, "production") || strings.EqualFold(environment, "prod")
		if production && os.Getenv("GCS_AI_ALLOW_DETERMINISTIC") != "true" {
			return nil, "", fmt.Errorf("deterministic embedding provider is not allowed in production")
		}
		return embedding.Deterministic{Dimensions: dimensions}, "deterministic-dev-v1", nil
	case "openai", "openai-compatible":
		model := strings.TrimSpace(os.Getenv("GCS_AI_EMBEDDING_MODEL"))
		apiKey := strings.TrimSpace(os.Getenv("GCS_AI_API_KEY"))
		production := strings.EqualFold(environment, "production") || strings.EqualFold(environment, "prod")
		if production && apiKey == "" {
			return nil, "", errors.New("GCS_AI_API_KEY is required for the production embedding provider")
		}
		batchSize, err := positiveEnvInt("GCS_AI_EMBEDDING_BATCH_SIZE", 20)
		if err != nil {
			return nil, "", err
		}
		provider, err := embedding.NewOpenAICompatible(os.Getenv("GCS_AI_BASE_URL"), apiKey, model, dimensions, batchSize)
		return provider, model, err
	default:
		return nil, "", fmt.Errorf("unsupported GCS_AI_EMBEDDING_PROVIDER %q", provider)
	}
}

func vectorStore(dimensions int) (*vector.Qdrant, error) {
	collection := strings.TrimSpace(os.Getenv("GCS_QDRANT_COLLECTION"))
	if collection == "" {
		collection = "cloudbox_chunks_qwen37_1024"
	}
	return vector.NewQdrant(os.Getenv("GCS_QDRANT_URL"), os.Getenv("GCS_QDRANT_API_KEY"), collection, dimensions)
}

func listenPort(defaultPort int) (int, error) {
	value := os.Getenv("GCS_SERVER_PORT")
	if value == "" {
		return defaultPort, nil
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid GCS_SERVER_PORT %q", value)
	}
	return port, nil
}

func healthHandler(mode string) http.Handler {
	engine := gin.New()
	engine.Use(gin.Recovery(), middleware.RequestIDMiddleware())
	_ = engine.SetTrustedProxies(nil)
	response := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"service": "ai", "mode": mode, "status": "ok"})
	}
	engine.GET("/healthz", response)
	engine.HEAD("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	return engine
}
