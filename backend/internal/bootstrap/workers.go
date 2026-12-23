package bootstrap

import (
	"context"
	"log/slog"
	"time"

	"go-cloud-storage/backend/pkg/config"
	fileApp "go-cloud-storage/backend/internal/modules/file/application"
)

func startRecycleCleanupWorkers(ctx context.Context, recycleService fileApp.RecycleService, mqCfg *config.RabbitMQConfig) {
	interval := 60 * time.Second
	if mqCfg != nil && mqCfg.ScanIntervalSeconds > 0 {
		interval = time.Duration(mqCfg.ScanIntervalSeconds) * time.Second
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		if _, err := recycleService.DispatchExpiredPurgeJobs(ctx, 200); err != nil && ctx.Err() == nil {
			slog.Error("dispatch recycle cleanup job failed", "error", err)
		}

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				n, dispatchErr := recycleService.DispatchExpiredPurgeJobs(ctx, 200)
				if dispatchErr != nil {
					if ctx.Err() == nil {
						slog.Error("dispatch recycle cleanup job failed", "error", dispatchErr)
					}
					continue
				}
				if n > 0 {
					slog.Info("dispatched recycle cleanup jobs", "count", n)
				}
			}
		}
	}()
}
