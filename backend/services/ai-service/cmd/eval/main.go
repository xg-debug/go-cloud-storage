package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	embedding "go-cloud-storage/backend/services/ai-service/internal/adapters/embedding"
	evaluation "go-cloud-storage/backend/services/ai-service/internal/evaluation"
)

func main() {
	baseURL := flag.String("base-url", os.Getenv("GCS_AI_BASE_URL"), "OpenAI-compatible base URL")
	apiKey := flag.String("api-key", os.Getenv("GCS_AI_API_KEY"), "provider API key")
	model := flag.String("model", os.Getenv("GCS_AI_EMBEDDING_MODEL"), "embedding model")
	dimensions := flag.Int("dimensions", envInt("GCS_AI_EMBEDDING_DIMENSIONS", 1024), "embedding dimensions")
	batchSize := flag.Int("batch-size", envInt("GCS_AI_EMBEDDING_BATCH_SIZE", 20), "provider batch size")
	k := flag.Int("k", 5, "retrieval cutoff")
	minRecall := flag.Float64("min-recall", 0.90, "minimum Recall@K")
	minMRR := flag.Float64("min-mrr", 0.75, "minimum MRR@K")
	timeout := flag.Duration("timeout", 3*time.Minute, "evaluation timeout")
	flag.Parse()

	if strings.TrimSpace(*apiKey) == "" {
		exitError("GCS_AI_API_KEY is required")
	}
	provider, err := embedding.NewOpenAICompatible(*baseURL, *apiKey, *model, *dimensions, *batchSize)
	if err != nil {
		exitError(err.Error())
	}
	dataset, err := evaluation.DefaultDataset()
	if err != nil {
		exitError(err.Error())
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	metrics, err := evaluation.Evaluate(ctx, provider, dataset, *k)
	if err != nil {
		exitError(err.Error())
	}
	output, err := json.MarshalIndent(metrics, "", "  ")
	if err != nil {
		exitError(err.Error())
	}
	fmt.Println(string(output))
	if metrics.RecallAtK < *minRecall || metrics.MRRAtK < *minMRR {
		os.Exit(2)
	}
}

func envInt(name string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 {
		return fallback
	}
	return parsed
}

func exitError(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
