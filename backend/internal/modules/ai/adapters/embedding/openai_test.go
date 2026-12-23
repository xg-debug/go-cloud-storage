package embedding

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenAICompatibleEmbeddingsPreserveInputOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Fatalf("unexpected request: %s", r.URL.Path)
		}
		var input struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if input.Model != "embed-model" || input.Dimensions != 2 || len(input.Input) != 2 {
			t.Fatalf("unexpected input: %#v", input)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"index":1,"embedding":[0,1]},{"index":0,"embedding":[1,0]}]}`))
	}))
	defer server.Close()
	provider, err := NewOpenAICompatible(server.URL+"/v1", "secret", "embed-model", 2, 20)
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := provider.Embed(context.Background(), []string{"first", "second"})
	if err != nil {
		t.Fatal(err)
	}
	if vectors[0][0] != 1 || vectors[1][1] != 1 {
		t.Fatalf("provider order was not normalized: %#v", vectors)
	}
}

func TestOpenAICompatibleRejectsWrongDimensions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1]}]}`))
	}))
	defer server.Close()
	provider, err := NewOpenAICompatible(server.URL, "", "embed-model", 2, 20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = provider.Embed(context.Background(), []string{"text"}); err == nil {
		t.Fatal("expected dimension mismatch")
	}
}

func TestOpenAICompatibleUsesConfiguredBatchSize(t *testing.T) {
	var batchSizes []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if input.Dimensions != 2 {
			t.Fatalf("dimensions=%d", input.Dimensions)
		}
		batchSizes = append(batchSizes, len(input.Input))
		items := make([]map[string]any, len(input.Input))
		for i := range input.Input {
			items[i] = map[string]any{"index": i, "embedding": []float32{float32(i), 1}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": items})
	}))
	defer server.Close()
	provider, err := NewOpenAICompatible(server.URL, "secret", "qwen3.7-text-embedding", 2, 20)
	if err != nil {
		t.Fatal(err)
	}
	texts := make([]string, 45)
	for i := range texts {
		texts[i] = "text"
	}
	vectors, err := provider.Embed(context.Background(), texts)
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 45 || len(batchSizes) != 3 || batchSizes[0] != 20 || batchSizes[1] != 20 || batchSizes[2] != 5 {
		t.Fatalf("vectors=%d batches=%v", len(vectors), batchSizes)
	}
}
