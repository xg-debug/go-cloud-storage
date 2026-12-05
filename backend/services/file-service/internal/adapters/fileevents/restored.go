package fileevents

import (
	"errors"

	"gorm.io/gorm"

	eventing "go-cloud-storage/backend/pkg/platform/eventing"
	ports "go-cloud-storage/backend/pkg/ports"
	domain "go-cloud-storage/backend/services/file-service/internal/domain"
)

// RestorePublisher writes lifecycle events to the file-service Outbox. The
// caller must pass the active restore transaction so metadata and events
// commit atomically.
type RestorePublisher struct{}

func (*RestorePublisher) QueueRestored(tx *gorm.DB, files []domain.File) error {
	if tx == nil {
		return errors.New("restore event requires file transaction")
	}
	for _, file := range files {
		if file.Id == "" || file.UserId <= 0 || file.IsDir || file.IsDeleted || file.OssObjectKey == "" {
			return errors.New("invalid restored file event")
		}
		event := ports.Event{
			Type:        "file.restored.v1",
			AggregateID: file.Id,
			UserID:      file.UserId,
			Data: map[string]any{
				"fileId": file.Id, "fileName": file.Name, "objectKey": file.OssObjectKey, "size": file.Size,
			},
		}
		if err := eventing.Enqueue(tx, event); err != nil {
			return err
		}
	}
	return nil
}
