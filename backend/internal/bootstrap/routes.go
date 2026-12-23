package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"go-cloud-storage/backend/pkg/config"
	contracts "go-cloud-storage/backend/pkg/contracts"
	middleware "go-cloud-storage/backend/pkg/httpmiddleware"
	cache "go-cloud-storage/backend/pkg/platform/cache"
	eventing "go-cloud-storage/backend/pkg/platform/eventing"
	transaction "go-cloud-storage/backend/pkg/platform/persistence"
	ports "go-cloud-storage/backend/pkg/ports"
	"go-cloud-storage/backend/pkg/utils"

	accountEmail "go-cloud-storage/backend/internal/modules/account/adapters/email"
	accountApp "go-cloud-storage/backend/internal/modules/account/application"
	accountTransport "go-cloud-storage/backend/internal/modules/account/transport"

	aiApp "go-cloud-storage/backend/internal/modules/ai/application"
	aiMessaging "go-cloud-storage/backend/internal/modules/ai/adapters/messaging"
	aiParser "go-cloud-storage/backend/internal/modules/ai/adapters/parser"
	aiRepo "go-cloud-storage/backend/internal/modules/ai/adapters/repository"
	aiTransport "go-cloud-storage/backend/internal/modules/ai/transport"

	sessioncache "go-cloud-storage/backend/internal/modules/file/adapters/cache"
	fileevents "go-cloud-storage/backend/internal/modules/file/adapters/fileevents"
	filePersist "go-cloud-storage/backend/internal/modules/file/adapters/persistence"
	fileRepoPkg "go-cloud-storage/backend/internal/modules/file/adapters/repository"
	fileApp "go-cloud-storage/backend/internal/modules/file/application"
	fileDomain "go-cloud-storage/backend/internal/modules/file/domain"
	fileTransport "go-cloud-storage/backend/internal/modules/file/transport"

	notifMsg "go-cloud-storage/backend/internal/modules/notification/adapters/messaging"
	notifRepoPkg "go-cloud-storage/backend/internal/modules/notification/adapters/repository"
	notifApp "go-cloud-storage/backend/internal/modules/notification/application"
	notifTransport "go-cloud-storage/backend/internal/modules/notification/transport"

	shareRepoPkg "go-cloud-storage/backend/internal/modules/share/adapters/repository"
	shareApp "go-cloud-storage/backend/internal/modules/share/application"
	shareTransport "go-cloud-storage/backend/internal/modules/share/transport"
)

func wrapHTTPHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Strip any client-supplied internal identity headers.
		r.Header.Del("X-User-ID")
		r.Header.Del("X-Auth-User")
		// Support both direct /api/* requests and reverse-proxy stripped paths.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			clone := r.Clone(r.Context())
			clone.URL.Path = strings.TrimPrefix(r.URL.Path, "/api")
			if clone.URL.RawPath != "" && strings.HasPrefix(clone.URL.RawPath, "/api/") {
				clone.URL.RawPath = strings.TrimPrefix(clone.URL.RawPath, "/api")
			}
			next.ServeHTTP(w, clone)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func startBackgroundWorkers(ctx context.Context, db *gorm.DB, storage ports.Storage, cfg *config.Config, aiEnabled bool, upload fileApp.UploadApplication, recycleService fileApp.RecycleService) error {
	mail := accountEmail.NewEmailService(cfg.SMTP.Host, cfg.SMTP.Port, cfg.SMTP.Username, cfg.SMTP.Password, cfg.SMTP.From)
	go accountApp.RunAvatarCleanup(ctx, db, storage)
	go accountApp.RunResetEmailWorker(ctx, db, mail, cfg.Server.PublicBaseURL)
	upload.StartChunkUploadCleanup(ctx)
	startRecycleCleanupWorkers(ctx, recycleService, &cfg.RabbitMQ)
	go fileApp.RunObjectCleanup(ctx, db, storage)
	go eventing.RunCleanup(ctx, db, 7*24*time.Hour, time.Hour)

	if !aiEnabled || cfg.RabbitMQ.URL == "" {
		return nil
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
	ensureErr := vectors.EnsureCollection(setupCtx)
	cancelSetup()
	if ensureErr != nil {
		return ensureErr
	}
	fileReader := &directAIFileReader{files: fileRepoPkg.NewFileRepository(db)}
	documents := aiRepo.NewDocumentRepository(db)
	processor := &aiApp.IndexProcessor{
		Documents:      documents,
		Files:          fileReader,
		Storage:        storage,
		TextParser:     aiParser.NewRegistry(),
		Embedder:       embedder,
		Vectors:        vectors,
		Lease:          5 * time.Minute,
		MaxAttempts:    5,
		ParserVersion:  currentParserVersion,
		EmbeddingModel: embeddingModel,
	}
	go eventing.Relay(ctx, db, cfg.RabbitMQ.URL)
	go eventing.Consume(ctx, cfg.RabbitMQ.URL, "cloudbox.ai", aiMessaging.FileEventHandler(db, fileReader))
	go runIndexer(ctx, processor)
	return nil
}

func setUp(ctx context.Context, db *gorm.DB, storage ports.Storage, cfg *config.Config, mode string, aiEnabled bool) (http.Handler, error) {
	ginServer := gin.New()
	ginServer.Use(gin.Recovery(), middleware.RequestIDMiddleware())
	if err := ginServer.SetTrustedProxies(cfg.Server.TrustedProxies); err != nil {
		return nil, err
	}
	health := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "mode": mode, "ai": aiEnabled})
	}
	ginServer.GET("/healthz", health)
	ginServer.HEAD("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })
	ginServer.Use(cors.New(cors.Config{
		AllowOrigins:     cfg.Server.AllowedOrigins,
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization", "X-CSRF-Token"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))
	middleware.InitRateLimiter(cfg.Security.RateLimitRPS, cfg.Security.RateLimitRPS*2)

	rdb := cache.GetClient()
	var eventBus ports.EventBus
	var restoreEvents fileApp.RestoreEventPublisher
	if aiEnabled {
		eventBus = &eventing.Publisher{DB: db}
		restoreEvents = &fileevents.RestorePublisher{}
	}

	// Shared repositories bridged strictly inside bootstrap.
	fileRepo := fileRepoPkg.NewFileRepository(db)
	quotaRepo := fileRepoPkg.NewStorageQuotaRepository(db)
	recycleRepo := fileRepoPkg.NewRecycleRepository(db)
	favoriteRepo := fileRepoPkg.NewFavoriteRepository(db)
	shareRepo := shareRepoPkg.NewEventShares(db, func(hookCtx context.Context, tx *gorm.DB, userID int, title, message, link string) (func(), error) {
		return notifMsg.CreateAndPublish(hookCtx, tx, rdb, userID, title, message, link)
	})
	shareIndex := &directShareIndex{shares: shareRepo, emitEvents: aiEnabled}
	shareFileReader := &directShareFileReader{files: fileRepo}

	uploadFiles := filePersist.NewGormUploadFileRepository(db)
	upload := fileApp.NewUploadApplication(
		uploadFiles,
		filePersist.NewGormUploadQuotaRepository(db),
		transaction.NewGormTransactionManager(db),
		sessioncache.NewRedisUploadSessionStore(rdb, 24*time.Hour, 48*time.Hour),
		storage,
		eventBus,
	)
	if cfgSetter, ok := upload.(interface{ SetUploadNotificationHook(fileApp.UploadNotificationHook) }); ok {
		cfgSetter.SetUploadNotificationHook(func(hookCtx context.Context, file *fileDomain.File) (func(), error) {
			tx := transaction.TransactionDB(hookCtx, db)
			return notifMsg.CreateAndPublish(hookCtx, tx, rdb, file.UserId, "文件上传完成", fmt.Sprintf("文件 %q 已成功上传", file.Name), "/")
		})
	}
	purge := fileApp.NewRecyclePurgeService(db, storage, recycleRepo, fileRepo, shareIndex, favoriteRepo, quotaRepo)
	recycleService := fileApp.NewRecycleService(db, recycleRepo, fileRepo, purge, nil, restoreEvents)

	if mode == "all" || mode == "worker" {
		if err := startBackgroundWorkers(ctx, db, storage, cfg, aiEnabled, upload, recycleService); err != nil {
			return nil, err
		}
	}
	if mode == "worker" {
		return wrapHTTPHandler(ginServer), nil
	}

	// 1. Account module (transactional provisioning + Redis identity cache)
	mail := accountEmail.NewEmailService(cfg.SMTP.Host, cfg.SMTP.Port, cfg.SMTP.Username, cfg.SMTP.Password, cfg.SMTP.From)
	identityCache := accountApp.NewRedisIdentityCache(rdb)
	userSvc := accountApp.NewUserService(db, storage, mail, cfg.Server.PublicBaseURL, provisionUserStorage(cfg.Security.DefaultQuotaGB), identityCache)
	authUsers := &accountTransport.LocalAuthUsers{Service: userSvc}
	loginCtrl := accountTransport.NewLoginController(authUsers)
	userCtrl := accountTransport.NewUserController(userSvc)
	authMiddleware := accountTransport.Authenticate(authUsers)

	protected := func(prefix string) *gin.RouterGroup {
		group := ginServer.Group(prefix)
		group.Use(authMiddleware, middleware.CSRFMiddleware(), middleware.RateLimitMiddleware())
		return group
	}

	ginServer.POST("/login", middleware.NewIPRateLimiter(10, time.Minute), loginCtrl.Login)
	ginServer.POST("/register", middleware.NewIPRateLimiter(5, time.Minute), loginCtrl.Register)
	ginServer.POST("/refresh-token", middleware.NewIPRateLimiter(30, time.Minute), loginCtrl.RefreshToken)
	ginServer.POST("/forgot-password", middleware.NewIPRateLimiter(3, 10*time.Minute), func(c *gin.Context) {
		var in contracts.ForgotPasswordDTO
		if c.ShouldBindJSON(&in) != nil {
			utils.Fail(c, http.StatusBadRequest, "参数错误")
			return
		}
		if err := authUsers.ForgotPassword(in.Email); err != nil {
			accountTransport.AccountOperationFailure(c, err, "邮箱格式无效")
			return
		}
		utils.Success(c, nil)
	})
	ginServer.POST("/reset-password", middleware.NewIPRateLimiter(5, 10*time.Minute), func(c *gin.Context) {
		var in contracts.ResetPasswordDTO
		if c.ShouldBindJSON(&in) != nil {
			utils.Fail(c, http.StatusBadRequest, "参数错误")
			return
		}
		if err := authUsers.ResetPassword(in.Token, in.Password); err != nil {
			accountTransport.AccountOperationFailure(c, err, "重置链接无效、已过期或密码不符合要求")
			return
		}
		utils.Success(c, nil)
	})
	ginServer.POST("/logout", middleware.JWTAuthMiddleware(authUsers.ValidateSession), middleware.CSRFMiddleware(), loginCtrl.Logout)

	protected("").GET("/me", userCtrl.GetProfile)
	userGroup := protected("user")
	userGroup.PUT("/update", userCtrl.UpdateProfile)
	userGroup.PUT("/password", userCtrl.UpdatePassword)
	userGroup.POST("/avatar", userCtrl.UpdateAvatar)

	// 2. File module
	fileService := fileApp.NewFileService(db, rdb, fileRepo, quotaRepo, shareIndex, storage)
	fileCtrl := fileTransport.NewFileController(fileService)
	uploadCtrl := fileTransport.NewUploadController(upload, cfg)
	downloadCtrl := fileTransport.NewDownloadController(fileApp.NewDownloadApplication(uploadFiles, storage))
	favoriteCtrl := fileTransport.NewFavoriteController(fileApp.NewFavoriteService(favoriteRepo, fileRepo, fileService))
	recycleCtrl := fileTransport.NewRecycleController(recycleService)
	categoryCtrl := fileTransport.NewCategoryController(fileApp.NewCategoryService(db, fileRepo, fileService), fileService)
	statsCtrl := fileTransport.NewStatsController(fileApp.NewStatsService(fileRepo, quotaRepo, shareIndex), fileApp.NewStorageQuotaService(quotaRepo))

	userGroup.GET("/stats", statsCtrl.GetUserDashboardStats)
	userGroup.GET("/quota", statsCtrl.GetUserStorage)

	fileGroup := protected("file")
	{
		fileGroup.POST("/list", fileCtrl.GetFiles)
		fileGroup.POST("/create-folder", fileCtrl.CreateFolder)

		fileGroup.POST("/upload", uploadCtrl.UploadFile)
		fileGroup.POST("/chunk/init", uploadCtrl.ChunkUploadInit)
		fileGroup.POST("/chunk/upload", uploadCtrl.ChunkUploadPart)
		fileGroup.POST("/chunk/sign", uploadCtrl.PrepareDirectChunkUpload)
		fileGroup.POST("/chunk/confirm", uploadCtrl.ConfirmDirectChunkUpload)
		fileGroup.POST("/chunk/merge", uploadCtrl.ChunkUploadMerge)
		fileGroup.POST("/chunk/cancel", uploadCtrl.ChunkUploadCancel)
		fileGroup.GET("/chunk/progress", uploadCtrl.GetChunkUploadProgress)

		fileGroup.DELETE("/:fileId", fileCtrl.Delete)
		fileGroup.POST("/batch-delete", fileCtrl.BatchDelete)
		fileGroup.POST("/batch-move", fileCtrl.BatchMove)
		fileGroup.POST("/ensure-folder-path", fileCtrl.EnsureFolderPath)
		fileGroup.POST("/rename", fileCtrl.Rename)
		fileGroup.GET("/folders/tree", fileCtrl.GetFolderTree)
		fileGroup.POST("/move", fileCtrl.MoveFile)
		fileGroup.POST("/copy", fileCtrl.CopyFile)
		fileGroup.GET("/preview/:fileId", fileCtrl.PreviewFile)
		fileGroup.GET("/preview-stream/:fileId", downloadCtrl.PreviewStream)
		fileGroup.GET("/recent", fileCtrl.GetRecentFiles)
		fileGroup.POST("/search", fileCtrl.SearchFiles)
		fileGroup.GET("/search/history", fileCtrl.GetSearchHistory)
		fileGroup.GET("/duplicates", fileCtrl.GetDuplicateFiles)
		fileGroup.DELETE("/search/history", fileCtrl.DeleteSearchHistory)
		fileGroup.GET("/download/:fileId", downloadCtrl.Download)
		fileGroup.GET("/download-info/:fileId", downloadCtrl.GetDownloadInfo)
		fileGroup.POST("/download-batch", fileCtrl.DownloadBatch)
	}

	favoriteGroup := protected("favorite")
	{
		favoriteGroup.GET("", favoriteCtrl.GetFavoriteList)
		favoriteGroup.POST("/:fileId", favoriteCtrl.Favorite)
		favoriteGroup.DELETE("/:fileId", favoriteCtrl.UnFavorite)
	}

	recycleGroup := protected("recycle")
	{
		recycleGroup.GET("", recycleCtrl.ListRecycleFiles)
		recycleGroup.DELETE("/:fileId", recycleCtrl.DeletePermanent)
		recycleGroup.DELETE("/batch", recycleCtrl.DeleteSelected)
		recycleGroup.DELETE("", recycleCtrl.ClearRecycleBin)
		recycleGroup.PUT("/:fileId/restore", recycleCtrl.RestoreFile)
		recycleGroup.PUT("/batch", recycleCtrl.RestoreSelected)
	}

	categoryGroup := protected("category")
	{
		categoryGroup.POST("/files", categoryCtrl.GetFilesByCategory)
	}

	// 3. Share module
	shareService := shareApp.NewShareService(shareRepo, shareFileReader, storage, nil)
	shareCtrl := shareTransport.NewShareController(shareService, middleware.NewShareBruteProtector(5, 15*time.Minute))
	shareGroup := protected("share")
	{
		shareGroup.POST("", shareCtrl.CreateShare)
		shareGroup.GET("", shareCtrl.GetUserShares)
		shareGroup.GET("/:shareId", shareCtrl.GetShareDetail)
		shareGroup.PUT("/:shareId", shareCtrl.UpdateShare)
		shareGroup.PUT("/:shareId/cancel", shareCtrl.CancelShare)
	}
	ginServer.GET("/s/:token", middleware.NewIPRateLimiter(60, time.Minute), shareCtrl.AccessShare)
	ginServer.GET("/s/:token/files", middleware.NewIPRateLimiter(60, time.Minute), shareCtrl.ListSharedFolder)
	ginServer.GET("/s/:token/preview", middleware.NewIPRateLimiter(60, time.Minute), shareCtrl.PreviewSharedFile)
	ginServer.GET("/s/:token/download", middleware.NewIPRateLimiter(60, time.Minute), shareCtrl.DownloadSharedFile)

	// 4. Notification module (direct DB write + Redis PubSub SSE fanout)
	broker := notifApp.NewSSEBroker()
	notificationCtrl := notifTransport.NewNotificationController(notifApp.NewNotificationService(notifRepoPkg.NewNotificationRepository(db), broker), broker)
	go notifMsg.NotificationFanout(ctx, rdb, broker)

	notificationGroup := protected("notification")
	{
		notificationGroup.GET("/stream", notificationCtrl.NotificationSSE)
		notificationGroup.GET("", notificationCtrl.GetNotifications)
		notificationGroup.GET("/unread-count", notificationCtrl.GetUnreadCount)
		notificationGroup.PUT("/:id/read", notificationCtrl.MarkAsRead)
		notificationGroup.PUT("/read-all", notificationCtrl.MarkAllAsRead)
		notificationGroup.DELETE("/:id", notificationCtrl.DeleteNotification)
		notificationGroup.DELETE("/all", notificationCtrl.DeleteAllNotifications)
	}

	// 5. Optional AI module (direct in-process file reader, zero internal HTTP RPC)
	if aiEnabled {
		dimensions, err := positiveEnvInt("GCS_AI_EMBEDDING_DIMENSIONS", 1024)
		if err != nil {
			return nil, err
		}
		embedder, _, err := embeddingProvider(cfg.Server.Env, dimensions)
		if err != nil {
			return nil, err
		}
		vectors, err := vectorStore(dimensions)
		if err != nil {
			return nil, err
		}
		minScore, err := searchMinScore(os.Getenv("GCS_AI_EMBEDDING_PROVIDER"))
		if err != nil {
			return nil, err
		}
		generator, chatModel, err := chatProvider(cfg.Server.Env)
		if err != nil {
			return nil, err
		}
		aiFiles := &directAIFileReader{files: fileRepo}
		documents := aiRepo.NewDocumentRepository(db)
		docCtrl := &aiTransport.DocumentController{Service: &aiApp.DocumentService{Documents: documents, Files: aiFiles, FileList: aiFiles, ParserVersion: currentParserVersion}}
		searchCtrl := &aiTransport.SearchController{Service: &aiApp.SearchService{Embedder: embedder, Vectors: vectors, Files: aiFiles, FolderFiles: aiFiles, MinScore: minScore}}
		summaryCtrl := &aiTransport.SummaryController{Service: &aiApp.SummaryService{
			Summaries: aiRepo.NewSummaryRepository(db),
			Documents: documents,
			Files:     aiFiles,
			Chunks:    vectors,
			Generator: generator,
			Model:     chatModel,
		}}

		aiGroup := protected("ai")
		aiGroup.GET("/files/:fileId/status", docCtrl.Status)
		aiGroup.POST("/files/:fileId/reindex", docCtrl.Reindex)
		aiGroup.GET("/files/:fileId/summary", summaryCtrl.Get)
		aiGroup.POST("/files/:fileId/summary", summaryCtrl.Generate)
		aiGroup.POST("/reindex-missing", docCtrl.Backfill)
		aiGroup.POST("/search", searchCtrl.Search)
	}

	return wrapHTTPHandler(ginServer), nil
}
