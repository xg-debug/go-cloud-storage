package evaluation

import (
	"context"
	"testing"
)

type fakeEmbedder struct {
	vectors map[string][]float32
}

func (f fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	result := make([][]float32, len(texts))
	for i, text := range texts {
		result[i] = f.vectors[text]
	}
	return result, nil
}

func TestDefaultDatasetHasThirtyQueries(t *testing.T) {
	dataset, err := DefaultDataset()
	if err != nil {
		t.Fatal(err)
	}
	if len(dataset.Documents) != 30 || len(dataset.Queries) != 30 {
		t.Fatalf("documents=%d queries=%d", len(dataset.Documents), len(dataset.Queries))
	}
}

func TestEvaluateCalculatesRecallAndMRRAtK(t *testing.T) {
	dataset := Dataset{
		Name:      "test",
		Documents: []Document{{ID: "a", Text: "doc-a"}, {ID: "b", Text: "doc-b"}, {ID: "c", Text: "doc-c"}},
		Queries:   []Query{{ID: "q1", Text: "query-a", RelevantIDs: []string{"a"}}, {ID: "q2", Text: "query-c", RelevantIDs: []string{"c"}}},
	}
	embedder := fakeEmbedder{vectors: map[string][]float32{
		"doc-a": {1, 0}, "doc-b": {0.8, 0.2}, "doc-c": {0, 1},
		"query-a": {1, 0}, "query-c": {1, 0},
	}}
	metrics, err := Evaluate(context.Background(), embedder, dataset, 2)
	if err != nil {
		t.Fatal(err)
	}
	if metrics.RecallAtK != 0.5 || metrics.MRRAtK != 0.5 || len(metrics.Misses) != 1 || metrics.Misses[0].QueryID != "q2" {
		t.Fatalf("unexpected metrics: %#v", metrics)
	}
}

func TestEvaluateRejectsUnknownRelevantDocument(t *testing.T) {
	dataset := Dataset{Name: "test", Documents: []Document{{ID: "a", Text: "doc"}}, Queries: []Query{{ID: "q", Text: "query", RelevantIDs: []string{"missing"}}}}
	if _, err := Evaluate(context.Background(), fakeEmbedder{}, dataset, 1); err == nil {
		t.Fatal("expected invalid dataset to fail")
	}
}
