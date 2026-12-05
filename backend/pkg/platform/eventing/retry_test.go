package eventing

import (
	"context"
	"errors"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"

	"go-cloud-storage/backend/pkg/ports"
)

type acknowledger struct{ acked, nacked, requeue bool }

func (a *acknowledger) Ack(uint64, bool) error { a.acked = true; return nil }
func (a *acknowledger) Nack(_ uint64, _ bool, requeue bool) error {
	a.nacked = true
	a.requeue = requeue
	return nil
}
func (a *acknowledger) Reject(_ uint64, requeue bool) error {
	a.nacked = true
	a.requeue = requeue
	return nil
}
func TestBoundedRetryAndPublishConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		attempt               any
		handleErr, publishErr error
		ack, dead, published  bool
	}{
		{"success", nil, nil, nil, true, false, false},
		{"first failure", nil, errors.New("offline"), nil, true, false, true},
		{"last retry", int32(4), errors.New("offline"), nil, true, false, true},
		{"exhausted", int32(5), errors.New("offline"), nil, false, true, false},
		{"malformed count", "bad", nil, nil, false, true, false},
		{"invalid event", nil, ErrInvalidEvent, nil, false, true, false},
		{"confirm failed", nil, errors.New("offline"), errors.New("broker offline"), false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &acknowledger{}
			headers := amqp.Table{}
			if tc.attempt != nil {
				headers[retryHeader] = tc.attempt
			}
			d := amqp.Delivery{Acknowledger: a, Headers: headers, MessageId: "id", Body: []byte(`{"eventId":"id","eventType":"file.uploaded.v1"}`)}
			published := false
			err := handleDelivery(context.Background(), "cloudbox.notification", d, func(context.Context, ports.Event) error { return tc.handleErr }, func(target string, p amqp.Publishing) error {
				published = true
				if a.acked {
					t.Fatal("acked before publish")
				}
				n, _ := retryCount(headers)
				if target != retryQueue("cloudbox.notification", n) || p.MessageId != "id" || p.DeliveryMode != amqp.Persistent {
					t.Fatal("incorrect retry destination/message")
				}
				count, ok := retryCount(p.Headers)
				if !ok || count != n+1 {
					t.Fatal("retry count not advanced")
				}
				return tc.publishErr
			})
			if (err != nil) != (tc.publishErr != nil) || a.acked != tc.ack || a.nacked != tc.dead || a.requeue || published != tc.published {
				t.Fatalf("err=%v ack=%+v published=%v", err, a, published)
			}
			if _, exists := headers[retryHeader]; tc.attempt == nil && exists {
				t.Fatal("mutated original")
			}
		})
	}
}
