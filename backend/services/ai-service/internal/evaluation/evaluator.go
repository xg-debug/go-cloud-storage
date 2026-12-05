package evaluation

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"

	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

//go:embed retrieval_eval_zh.json
var defaultDataset []byte

type Document struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Query struct {
	ID          string   `json:"id"`
	Text        string   `json:"text"`
	RelevantIDs []string `json:"relevant_ids"`
}

type Dataset struct {
	Name      string     `json:"name"`
	Documents []Document `json:"documents"`
	Queries   []Query    `json:"queries"`
}

type Miss struct {
	QueryID      string   `json:"query_id"`
	ExpectedIDs  []string `json:"expected_ids"`
	RetrievedIDs []string `json:"retrieved_ids"`
}

type Metrics struct {
	Dataset   string  `json:"dataset"`
	Documents int     `json:"documents"`
	Queries   int     `json:"queries"`
	K         int     `json:"k"`
	RecallAtK float64 `json:"recall_at_k"`
	MRRAtK    float64 `json:"mrr_at_k"`
	Misses    []Miss  `json:"misses,omitempty"`
}

func DefaultDataset() (Dataset, error) {
	var dataset Dataset
	if err := json.Unmarshal(defaultDataset, &dataset); err != nil {
		return Dataset{}, fmt.Errorf("decode embedded retrieval dataset: %w", err)
	}
	if err := validateDataset(dataset); err != nil {
		return Dataset{}, err
	}
	return dataset, nil
}

func Evaluate(ctx context.Context, embedder ports.Embedder, dataset Dataset, k int) (Metrics, error) {
	if embedder == nil {
		return Metrics{}, errors.New("embedder is required")
	}
	if err := validateDataset(dataset); err != nil {
		return Metrics{}, err
	}
	if k < 1 || k > len(dataset.Documents) {
		return Metrics{}, errors.New("evaluation k must be within the document count")
	}

	documentTexts := make([]string, len(dataset.Documents))
	for i := range dataset.Documents {
		documentTexts[i] = dataset.Documents[i].Text
	}
	documentVectors, err := embedder.Embed(ctx, documentTexts)
	if err != nil {
		return Metrics{}, fmt.Errorf("embed evaluation documents: %w", err)
	}
	queryTexts := make([]string, len(dataset.Queries))
	for i := range dataset.Queries {
		queryTexts[i] = dataset.Queries[i].Text
	}
	queryVectors, err := embedder.Embed(ctx, queryTexts)
	if err != nil {
		return Metrics{}, fmt.Errorf("embed evaluation queries: %w", err)
	}
	if len(documentVectors) != len(dataset.Documents) || len(queryVectors) != len(dataset.Queries) {
		return Metrics{}, errors.New("embedding provider returned an unexpected evaluation vector count")
	}

	metrics := Metrics{Dataset: dataset.Name, Documents: len(dataset.Documents), Queries: len(dataset.Queries), K: k}
	var reciprocalRank float64
	var recalled int
	for queryIndex, query := range dataset.Queries {
		type scoredDocument struct {
			id    string
			score float64
		}
		scored := make([]scoredDocument, len(dataset.Documents))
		for documentIndex, document := range dataset.Documents {
			score, cosineErr := cosine(queryVectors[queryIndex], documentVectors[documentIndex])
			if cosineErr != nil {
				return Metrics{}, fmt.Errorf("score query %q against document %q: %w", query.ID, document.ID, cosineErr)
			}
			scored[documentIndex] = scoredDocument{id: document.ID, score: score}
		}
		sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
		relevant := make(map[string]struct{}, len(query.RelevantIDs))
		for _, id := range query.RelevantIDs {
			relevant[id] = struct{}{}
		}
		retrieved := make([]string, k)
		firstRank := 0
		for rank := 0; rank < k; rank++ {
			retrieved[rank] = scored[rank].id
			if _, ok := relevant[scored[rank].id]; ok && firstRank == 0 {
				firstRank = rank + 1
			}
		}
		if firstRank > 0 {
			recalled++
			reciprocalRank += 1 / float64(firstRank)
		} else {
			metrics.Misses = append(metrics.Misses, Miss{QueryID: query.ID, ExpectedIDs: query.RelevantIDs, RetrievedIDs: retrieved})
		}
	}
	metrics.RecallAtK = float64(recalled) / float64(len(dataset.Queries))
	metrics.MRRAtK = reciprocalRank / float64(len(dataset.Queries))
	return metrics, nil
}

func validateDataset(dataset Dataset) error {
	if dataset.Name == "" || len(dataset.Documents) == 0 || len(dataset.Queries) == 0 {
		return errors.New("evaluation dataset name, documents and queries are required")
	}
	documents := make(map[string]struct{}, len(dataset.Documents))
	for _, document := range dataset.Documents {
		if document.ID == "" || document.Text == "" {
			return errors.New("evaluation documents require an ID and text")
		}
		if _, exists := documents[document.ID]; exists {
			return fmt.Errorf("duplicate evaluation document ID %q", document.ID)
		}
		documents[document.ID] = struct{}{}
	}
	queries := make(map[string]struct{}, len(dataset.Queries))
	for _, query := range dataset.Queries {
		if query.ID == "" || query.Text == "" || len(query.RelevantIDs) == 0 {
			return errors.New("evaluation queries require an ID, text and relevant documents")
		}
		if _, exists := queries[query.ID]; exists {
			return fmt.Errorf("duplicate evaluation query ID %q", query.ID)
		}
		queries[query.ID] = struct{}{}
		for _, id := range query.RelevantIDs {
			if _, exists := documents[id]; !exists {
				return fmt.Errorf("query %q references unknown document %q", query.ID, id)
			}
		}
	}
	return nil
}

func cosine(left, right []float32) (float64, error) {
	if len(left) == 0 || len(left) != len(right) {
		return 0, errors.New("vectors must be non-empty and have equal dimensions")
	}
	var dot, leftNorm, rightNorm float64
	for i := range left {
		l := float64(left[i])
		r := float64(right[i])
		dot += l * r
		leftNorm += l * l
		rightNorm += r * r
	}
	if leftNorm == 0 || rightNorm == 0 {
		return 0, errors.New("cosine similarity does not accept zero vectors")
	}
	return dot / (math.Sqrt(leftNorm) * math.Sqrt(rightNorm)), nil
}
