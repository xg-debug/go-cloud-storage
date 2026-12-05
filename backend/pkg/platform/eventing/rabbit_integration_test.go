package eventing

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"

	"go-cloud-storage/backend/pkg/ports"
)

// Only enabled against an explicitly supplied disposable test broker.
func TestRabbitRetryIntegration(t *testing.T) {
	address := os.Getenv("GCS_TEST_AMQP_URL")
	if address == "" {
		t.Skip("requires disposable GCS_TEST_AMQP_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, ch, err := connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	defer ch.Close()
	queue := "cloudbox.test." + uuid.NewString()
	dead := queue + ".dead"
	if _, err = ch.QueueDeclare(dead, true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = ch.QueueDeclare(queue, true, false, false, false, amqp.Table{"x-dead-letter-exchange": "", "x-dead-letter-routing-key": dead}); err != nil {
		t.Fatal(err)
	}
	if _, err = ch.QueueDeclare(retryQueue(queue, 0), true, false, false, false, amqp.Table{"x-message-ttl": int64(1000), "x-dead-letter-exchange": "", "x-dead-letter-routing-key": queue}); err != nil {
		t.Fatal(err)
	}
	defer ch.QueueDelete(dead, false, false, false)
	defer ch.QueueDelete(queue, false, false, false)
	defer ch.QueueDelete(retryQueue(queue, 0), false, false, false)
	received := make(chan time.Time, 2)
	consumerCtx, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	attempts := 0
	go func() {
		defer close(ended)
		Consume(consumerCtx, address, queue, func(_ context.Context, e ports.Event) error {
			if e.ID == "retry" {
				attempts++
				received <- time.Now()
				if attempts == 1 {
					return errors.New("temporary")
				}
				return nil
			}
			return errors.New("permanent")
		})
	}()
	defer func() { stop(); <-ended }()
	publish := func(id string, headers amqp.Table) {
		data, _ := json.Marshal(ports.Event{ID: id, Type: "test"})
		if err := ch.PublishWithContext(ctx, "", queue, false, false, amqp.Publishing{Body: data, Headers: headers, DeliveryMode: amqp.Persistent}); err != nil {
			t.Fatal(err)
		}
	}
	publish("retry", nil)
	// Use an explicit count in the handler (channel consumption must not control it).
	var times []time.Time
	for len(times) < 2 {
		select {
		case at := <-received:
			times = append(times, at)
		case <-ctx.Done():
			t.Fatal("retry was not delivered")
		}
	}
	if times[1].Sub(times[0]) < 800*time.Millisecond {
		t.Fatal("retry did not wait for TTL")
	}
	publish("exhausted", amqp.Table{retryHeader: int32(len(retryDelays))})
	for ctx.Err() == nil {
		msg, ok, err := ch.Get(dead, true)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			var event ports.Event
			if json.Unmarshal(msg.Body, &event) != nil || event.ID != "exhausted" {
				t.Fatal("wrong dead letter")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("exhausted message did not reach dead queue")
}
