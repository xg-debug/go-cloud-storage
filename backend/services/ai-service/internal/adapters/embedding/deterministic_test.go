package embedding

import (
	"context"
	"math"
	"reflect"
	"testing"
)

func TestDeterministicEmbedderIsStableAndNormalized(t *testing.T) {
	embedder := Deterministic{Dimensions: 1024}
	first, err := embedder.Embed(context.Background(), []string{"CloudBox 云盘 document"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := embedder.Embed(context.Background(), []string{"CloudBox 云盘 document"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("same input produced different embeddings")
	}
	if len(first) != 1 || len(first[0]) != 1024 {
		t.Fatalf("unexpected shape: %#v", first)
	}
	var norm float64
	for _, value := range first[0] {
		norm += float64(value * value)
	}
	if math.Abs(math.Sqrt(norm)-1) > 0.0001 {
		t.Fatalf("embedding is not normalized: %f", math.Sqrt(norm))
	}
}

func TestDeterministicEmbedderHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Deterministic{Dimensions: 1024}).Embed(ctx, []string{"text"}); err == nil {
		t.Fatal("expected cancellation error")
	}
}
