package vector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	domain "go-cloud-storage/backend/services/ai-service/internal/domain"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

func TestQdrantPayloadRoundTrip(t *testing.T) {
	want := domain.Chunk{UserID: 7, FileID: "file", FileVersion: 2, FileName: "note.md", MIMEType: "text/markdown", Index: 3, Heading: "Title", Text: "hello", ContentHash: "hash"}
	got, err := chunkFromPayload(payload(want))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("round trip mismatch: got %#v want %#v", got, want)
	}
}

func TestQdrantUpsertUsesTenantPayload(t *testing.T) {
	var request struct {
		Points []struct {
			Payload map[string]any `json:"payload"`
		} `json:"points"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/collections/chunks/points" || r.URL.Query().Get("wait") != "true" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	store, err := NewQdrant(server.URL, "secret", "chunks", 8)
	if err != nil {
		t.Fatal(err)
	}
	chunk := domain.Chunk{PointID: "id", UserID: 9, FileID: "file", FileVersion: 1, Text: "text"}
	if err = store.Upsert(context.Background(), []domain.Chunk{chunk}, [][]float32{{1, 0, 0, 0, 0, 0, 0, 0}}); err != nil {
		t.Fatal(err)
	}
	if len(request.Points) != 1 || request.Points[0].Payload[payloadUserID] != float64(9) {
		t.Fatalf("tenant payload missing: %#v", request)
	}
}

func TestQdrantRejectsMalformedPayload(t *testing.T) {
	if _, err := chunkFromPayload(map[string]any{"user_id": 1}); err == nil {
		t.Fatal("expected malformed payload error")
	}
}

func TestQdrantRejectsExistingCollectionWithWrongDimensions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":{"config":{"params":{"vectors":{"size":16,"distance":"Cosine"}}}}}`))
	}))
	defer server.Close()
	store, err := NewQdrant(server.URL, "", "chunks", 8)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.EnsureCollection(context.Background()); err == nil {
		t.Fatal("expected incompatible collection configuration to fail")
	}
}

func TestQdrantSearchAlwaysFiltersByUser(t *testing.T) {
	var request struct {
		Filter struct {
			Must []struct {
				Key   string `json:"key"`
				Match struct {
					Value any `json:"value"`
				} `json:"match"`
			} `json:"must"`
		} `json:"filter"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":{"points":[]}}`))
	}))
	defer server.Close()
	store, err := NewQdrant(server.URL, "", "chunks", 8)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Search(context.Background(), make([]float32, 8), ports.SearchFilter{UserID: 42}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(request.Filter.Must) == 0 || request.Filter.Must[0].Key != payloadUserID || request.Filter.Must[0].Match.Value != float64(42) {
		t.Fatalf("mandatory tenant filter missing: %#v", request)
	}
}
