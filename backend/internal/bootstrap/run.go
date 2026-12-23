package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"gorm.io/gorm"

	"go-cloud-storage/backend/pkg/config"
	"go-cloud-storage/backend/pkg/logger"
	cache "go-cloud-storage/backend/pkg/platform/cache"
	eventing "go-cloud-storage/backend/pkg/platform/eventing"
	minioclient "go-cloud-storage/backend/pkg/platform/minio"
	mysql "go-cloud-storage/backend/pkg/platform/mysql"
	platformstorage "go-cloud-storage/backend/pkg/platform/storage"
	ports "go-cloud-storage/backend/pkg/ports"
	"go-cloud-storage/backend/pkg/server"
	"go-cloud-storage/backend/pkg/utils"

	accountDomain "go-cloud-storage/backend/internal/modules/account/domain"
	aiDomain "go-cloud-storage/backend/internal/modules/ai/domain"
	fileMigrations "go-cloud-storage/backend/internal/modules/file/adapters/migrations"
	fileDomain "go-cloud-storage/backend/internal/modules/file/domain"
	notifDomain "go-cloud-storage/backend/internal/modules/notification/domain"
	shareDomain "go-cloud-storage/backend/internal/modules/share/domain"
)

func resolveMode() (string, error) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("GCS_MODE")))
	if mode == "" {
		return "all", nil
	}
	switch mode {
	case "all", "api", "worker":
		return mode, nil
	default:
		return "", fmt.Errorf("unsupported GCS_MODE %q (expected all, api, or worker)", mode)
	}
}

func resolveAIEnabled() bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("GCS_AI_ENABLED")))
	return raw != "false" && raw != "0" && raw != "no"
}

func Main() {
	if err := Run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func Run() error {
	mode, err := resolveMode()
	if err != nil {
		return err
	}
	aiEnabled := resolveAIEnabled()

	cfg, err := config.LoadConfig()
	if err != nil {
		return err
	}
	logger.Init(cfg.Server.Env)

	if len(cfg.JWT.Secret) < 32 {
		return fmt.Errorf("GCS_JWT_SECRET requires at least 32 bytes")
	}
	utils.InitJWTSecret(cfg.JWT.Secret)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err = mysql.InitDB(&cfg.Database); err != nil {
		return err
	}
	defer mysql.Close()
	db := mysql.GormDB
	if os.Getenv("GCS_AUTO_MIGRATE") == "true" && mode != "worker" {
		if err = migrate(db, aiEnabled); err != nil {
			return err
		}
	}

	if !cfg.Redis.Enabled {
		return fmt.Errorf("Redis required")
	}
	if err = cache.InitRedis(&cfg.Redis); err != nil {
		return err
	}
	defer cache.Close()

	if aiEnabled && (mode == "all" || mode == "worker") && cfg.RabbitMQ.URL == "" {
		return fmt.Errorf("RabbitMQ URL required when GCS_AI_ENABLED=true in %s mode", mode)
	}

	storage, err := initStorage(cfg)
	if err != nil {
		return err
	}

	handler, err := setUp(ctx, db, storage, cfg, mode, aiEnabled)
	if err != nil {
		return err
	}
	port := cfg.Server.Port
	if port <= 0 {
		if mode == "worker" {
			port = 8090
		} else {
			port = 8081
		}
	}
	return server.Run(ctx, fmt.Sprintf(":%d", port), handler)
}

func initStorage(cfg *config.Config) (ports.Storage, error) {
	if cfg.Minio.Endpoint == "" {
		return nil, fmt.Errorf("MinIO configuration required")
	}
	if cfg.Minio.Region == "" {
		cfg.Minio.Region = "us-east-1"
	}
	minioSvc, err := minioclient.NewMinioService(&cfg.Minio)
	if err != nil {
		return nil, err
	}
	return platformstorage.NewMinIOStorageV2(minioSvc), nil
}

func migrate(db *gorm.DB, aiEnabled bool) error {
	models := []any{
		&accountDomain.User{},
		&accountDomain.PasswordResetToken{},
		&accountDomain.AvatarDeletion{},
		&accountDomain.ResetEmailJob{},
		&fileDomain.File{},
		&fileDomain.StorageQuota{},
		&fileDomain.Favorite{},
		&fileDomain.RecycleBin{},
		&fileDomain.ObjectDeletion{},
		&shareDomain.Share{},
		&notifDomain.Notification{},
		&eventing.Outbox{},
		&eventing.Inbox{},
	}
	if aiEnabled {
		models = append(models, &aiDomain.Document{}, &aiDomain.DocumentSummary{})
	}
	if err := db.AutoMigrate(models...); err != nil {
		return err
	}
	return fileMigrations.EnsureFileConstraints(db)
}
