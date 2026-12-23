package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	aiChat "go-cloud-storage/backend/internal/modules/ai/adapters/chat"
	aiEmbedding "go-cloud-storage/backend/internal/modules/ai/adapters/embedding"
	aiVector "go-cloud-storage/backend/internal/modules/ai/adapters/vector"
	aiApp "go-cloud-storage/backend/internal/modules/ai/application"
	aiPorts "go-cloud-storage/backend/internal/modules/ai/ports"
)

const currentParserVersion = "multi-v2"

func runIndexer(ctx context.Context, processor *aiApp.IndexProcessor) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		for range 8 {
			worked, err := processor.ProcessOne(ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				slog.Warn("AI indexing attempt failed", "error", err)
			}
			if !worked || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func positiveEnvInt(name string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	number, err := strconv.Atoi(value)
	if err != nil || number < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return number, nil
}

func searchMinScore(providerEnv string) (float32, error) {
	if raw := strings.TrimSpace(os.Getenv("GCS_AI_SEARCH_MIN_SCORE")); raw != "" {
		value, err := strconv.ParseFloat(raw, 32)
		if err != nil || value < 0 || value > 1 {
			return 0, fmt.Errorf("GCS_AI_SEARCH_MIN_SCORE must be between 0 and 1")
		}
		return float32(value), nil
	}
	switch strings.ToLower(strings.TrimSpace(providerEnv)) {
	case "openai", "openai-compatible":
		return 0.45, nil
	default:
		return 0, nil
	}
}

func embeddingProvider(environment string, dimensions int) (aiPorts.Embedder, string, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("GCS_AI_EMBEDDING_PROVIDER")))
	if provider == "" {
		provider = "deterministic"
	}
	switch provider {
	case "deterministic":
		production := strings.EqualFold(environment, "production") || strings.EqualFold(environment, "prod")
		if production && os.Getenv("GCS_AI_ALLOW_DETERMINISTIC") != "true" {
			return nil, "", fmt.Errorf("deterministic embedding provider is not allowed in production")
		}
		return aiEmbedding.Deterministic{Dimensions: dimensions}, "deterministic-dev-v1", nil
	case "openai", "openai-compatible":
		model := strings.TrimSpace(os.Getenv("GCS_AI_EMBEDDING_MODEL"))
		apiKey := strings.TrimSpace(os.Getenv("GCS_AI_API_KEY"))
		production := strings.EqualFold(environment, "production") || strings.EqualFold(environment, "prod")
		if production && apiKey == "" {
			return nil, "", errors.New("GCS_AI_API_KEY is required for the production embedding provider")
		}
		batchSize, err := positiveEnvInt("GCS_AI_EMBEDDING_BATCH_SIZE", 20)
		if err != nil {
			return nil, "", err
		}
		client, err := aiEmbedding.NewOpenAICompatible(os.Getenv("GCS_AI_BASE_URL"), apiKey, model, dimensions, batchSize)
		return client, model, err
	default:
		return nil, "", fmt.Errorf("unsupported GCS_AI_EMBEDDING_PROVIDER %q", provider)
	}
}

func chatProvider(environment string) (aiPorts.TextGenerator, string, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("GCS_AI_CHAT_PROVIDER")))
	if provider == "" {
		provider = strings.ToLower(strings.TrimSpace(os.Getenv("GCS_AI_EMBEDDING_PROVIDER")))
	}
	if provider == "" {
		provider = "deterministic"
	}
	switch provider {
	case "disabled", "none":
		return nil, "", nil
	case "deterministic", "extractive":
		production := strings.EqualFold(environment, "production") || strings.EqualFold(environment, "prod")
		if production && os.Getenv("GCS_AI_ALLOW_DETERMINISTIC") != "true" {
			return nil, "", fmt.Errorf("extractive chat provider is not allowed in production")
		}
		return aiChat.Extractive{}, "extractive-dev-v1", nil
	case "openai", "openai-compatible":
		baseURL := strings.TrimSpace(os.Getenv("GCS_AI_CHAT_BASE_URL"))
		if baseURL == "" {
			baseURL = strings.TrimSpace(os.Getenv("GCS_AI_BASE_URL"))
		}
		apiKey := strings.TrimSpace(os.Getenv("GCS_AI_CHAT_API_KEY"))
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("GCS_AI_API_KEY"))
		}
		model := strings.TrimSpace(os.Getenv("GCS_AI_CHAT_MODEL"))
		if model == "" {
			model = "qwen-plus"
		}
		production := strings.EqualFold(environment, "production") || strings.EqualFold(environment, "prod")
		if production && apiKey == "" {
			return nil, "", errors.New("GCS_AI_CHAT_API_KEY or GCS_AI_API_KEY is required for the production chat provider")
		}
		client, err := aiChat.NewOpenAICompatible(baseURL, apiKey, model)
		return client, model, err
	default:
		return nil, "", fmt.Errorf("unsupported GCS_AI_CHAT_PROVIDER %q", provider)
	}
}

func vectorStore(dimensions int) (*aiVector.Qdrant, error) {
	collection := strings.TrimSpace(os.Getenv("GCS_QDRANT_COLLECTION"))
	if collection == "" {
		collection = "cloudbox_chunks_qwen37_1024"
	}
	return aiVector.NewQdrant(os.Getenv("GCS_QDRANT_URL"), os.Getenv("GCS_QDRANT_API_KEY"), collection, dimensions)
}
