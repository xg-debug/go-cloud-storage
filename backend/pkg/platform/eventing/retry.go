package eventing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go-cloud-storage/backend/pkg/ports"
)

var retryDelays = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second, 2 * time.Minute, 5 * time.Minute}

const retryHeader = "x-cloudbox-retry"

func retryQueue(queue string, attempt int) string {
	return fmt.Sprintf("%s.retry.%d", queue, attempt+1)
}

func retryCount(headers amqp.Table) (int, bool) {
	value, exists := headers[retryHeader]
	if !exists {
		return 0, true
	}
	var n int64
	switch v := value.(type) {
	case int:
		n = int64(v)
	case int32:
		n = int64(v)
	case int64:
		n = v
	default:
		return 0, false
	}
	if n < 0 || n > int64(len(retryDelays)) {
		return 0, false
	}
	return int(n), true
}

// Persist the retry (publisher confirm) before acknowledging the original.
// A crash between these operations may duplicate delivery; transactional Inbox
// still provides business deduplication. Never re-publish using the topic
// exchange: only the failing consumer's queue should receive its retry.
func handleDelivery(ctx context.Context, queue string, d amqp.Delivery, handle func(context.Context, ports.Event) error, publish func(string, amqp.Publishing) error) error {
	var event ports.Event
	attempt, valid := retryCount(d.Headers)
	if !valid || json.Unmarshal(d.Body, &event) != nil || event.ID == "" || event.Type == "" {
		slog.Warn("invalid event sent to dead-letter queue", "queue", queue, "messageId", d.MessageId)
		return d.Nack(false, false)
	}
	err := handle(ctx, event)
	if err == nil {
		return d.Ack(false)
	}
	if errors.Is(err, ErrInvalidEvent) || attempt >= len(retryDelays) {
		slog.Warn("event retries exhausted or event invalid", "queue", queue, "eventId", event.ID, "attempt", attempt, "error", err)
		return d.Nack(false, false)
	}
	slog.Warn("event retry scheduled", "queue", queue, "eventId", event.ID, "attempt", attempt+1, "delay", retryDelays[attempt], "error", err)
	headers := amqp.Table{}
	for k, v := range d.Headers {
		headers[k] = v
	}
	headers[retryHeader] = int32(attempt + 1)
	if err = publish(retryQueue(queue, attempt), amqp.Publishing{Headers: headers, ContentType: d.ContentType, DeliveryMode: amqp.Persistent, MessageId: d.MessageId, Body: d.Body, Timestamp: d.Timestamp}); err != nil {
		// Returning closes the channel; the broker requeues the unacknowledged original.
		return fmt.Errorf("publish retry: %w", err)
	}
	return d.Ack(false)
}
