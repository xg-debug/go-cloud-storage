package messaging

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"

	application "go-cloud-storage/backend/internal/modules/notification/application"
	domain "go-cloud-storage/backend/internal/modules/notification/domain"
)

const notificationChannel = "cloudbox.notifications.v1"

// CreateAndPublish persists a notification inside the caller's DB transaction
// and returns an after-commit callback that broadcasts it via Redis PubSub so
// SSE clients on any API instance receive it without a RabbitMQ roundtrip.
func CreateAndPublish(ctx context.Context, tx *gorm.DB, rdb *redis.Client, userID int, title, message, link string) (func(), error) {
	if tx == nil || userID <= 0 {
		return nil, nil
	}
	n := domain.Notification{
		UserID:  uint(userID),
		Title:   title,
		Message: message,
		Type:    "success",
		Link:    link,
	}
	if err := tx.WithContext(ctx).Create(&n).Error; err != nil {
		return nil, err
	}
	if rdb == nil {
		return nil, nil
	}
	payload, err := json.Marshal(n)
	if err != nil {
		return nil, err
	}
	return func() {
		if pubErr := rdb.Publish(context.Background(), notificationChannel, payload).Err(); pubErr != nil {
			slog.Warn("publish notification SSE fanout failed", "userId", userID, "error", pubErr)
		}
	}, nil
}

// NotificationFanout subscribes to Redis PubSub and delivers real-time SSE notifications to local connections.
func NotificationFanout(ctx context.Context, rdb *redis.Client, broker *application.SSEBroker) {
	if rdb == nil || broker == nil {
		return
	}
	subscription := rdb.Subscribe(ctx, notificationChannel)
	defer subscription.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case message, ok := <-subscription.Channel():
			if !ok {
				return
			}
			var n domain.Notification
			if json.Unmarshal([]byte(message.Payload), &n) == nil {
				broker.SendToUser(int(n.UserID), "notification", map[string]any{"id": n.ID, "title": n.Title, "message": n.Message, "type": n.Type, "link": n.Link})
			}
		}
	}
}
