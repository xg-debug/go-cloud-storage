package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"

	eventing "go-cloud-storage/backend/pkg/platform/eventing"
	eventports "go-cloud-storage/backend/pkg/ports"
	repository "go-cloud-storage/backend/services/ai-service/internal/adapters/repository"
	application "go-cloud-storage/backend/services/ai-service/internal/application"
	aiports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

func FileEventHandler(db *gorm.DB, files application.FileReader) func(context.Context, eventports.Event) error {
	return func(ctx context.Context, event eventports.Event) error {
		if event.Type == "file.deleted.v1" {
			if event.ID == "" {
				return eventing.ErrInvalidEvent
			}
			data, err := json.Marshal(event.Data)
			if err != nil {
				return eventing.ErrInvalidEvent
			}
			var versions map[string]int64
			if json.Unmarshal(data, &versions) != nil || len(versions) == 0 {
				return eventing.ErrInvalidEvent
			}
			for id, version := range versions {
				if id == "" || version < 0 {
					return eventing.ErrInvalidEvent
				}
			}
			return eventing.Apply(db.WithContext(ctx), event.ID, func(tx *gorm.DB) error {
				now := time.Now()
				for id, version := range versions {
					if err := repository.QueueDeletion(tx, id, version, now); err != nil {
						return err
					}
				}
				return nil
			})
		}
		if event.Type != "file.uploaded.v1" && event.Type != "file.restored.v1" {
			return nil
		}
		if event.ID == "" || event.UserID <= 0 || event.AggregateID == "" {
			return eventing.ErrInvalidEvent
		}
		data, err := json.Marshal(event.Data)
		if err != nil {
			return eventing.ErrInvalidEvent
		}
		var payload struct {
			FileID    string `json:"fileId"`
			FileName  string `json:"fileName"`
			ObjectKey string `json:"objectKey"`
			Size      int64  `json:"size"`
		}
		if json.Unmarshal(data, &payload) != nil || payload.FileID == "" || payload.FileID != event.AggregateID || payload.FileName == "" || payload.ObjectKey == "" || payload.Size < 0 {
			return eventing.ErrInvalidEvent
		}
		file, err := files.Get(ctx, event.UserID, payload.FileID)
		if err != nil {
			if errors.Is(err, aiports.ErrFileNotFound) {
				return eventing.Apply(db.WithContext(ctx), event.ID, func(*gorm.DB) error { return nil })
			}
			return err
		}
		if file == nil || file.IsDir || file.IsDeleted || file.OssObjectKey != payload.ObjectKey || file.UserId != event.UserID {
			return eventing.ErrInvalidEvent
		}
		mimeType, supported := application.SupportedMIME(file.Name, file.FileExtension)
		return eventing.Apply(db.WithContext(ctx), event.ID, func(tx *gorm.DB) error {
			document := application.DocumentFromFile(event.UserID, file, mimeType)
			if !supported {
				return repository.UpsertUnsupported(tx, document)
			}
			err := repository.Queue(tx, document)
			if errors.Is(err, repository.ErrBusy) {
				return nil
			}
			return err
		})
	}
}
