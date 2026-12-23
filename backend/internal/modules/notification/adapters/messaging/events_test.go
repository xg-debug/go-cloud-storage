package messaging

import (
	"context"
	"testing"
)

func TestCreateAndPublishNoopWithoutTxOrUser(t *testing.T) {
	cb, err := CreateAndPublish(context.Background(), nil, nil, 1, "t", "m", "/")
	if err != nil || cb != nil {
		t.Fatalf("expected noop for nil tx, got cb=%v err=%v", cb != nil, err)
	}
	cb, err = CreateAndPublish(context.Background(), nil, nil, 0, "t", "m", "/")
	if err != nil || cb != nil {
		t.Fatalf("expected noop for invalid user, got cb=%v err=%v", cb != nil, err)
	}
}
