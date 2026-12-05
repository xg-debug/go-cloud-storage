package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type OpenAICompatible struct {
	BaseURL    string
	APIKey     string
	Model      string
	Dimensions int
	BatchSize  int
	HTTP       *http.Client
}

func NewOpenAICompatible(baseURL, apiKey, model string, dimensions, batchSize int) (*OpenAICompatible, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("embedding base URL must be an http(s) URL without credentials or query")
	}
	if strings.TrimSpace(model) == "" || dimensions < 1 || batchSize < 1 || batchSize > 128 {
		return nil, errors.New("embedding model, dimensions and batch size are required")
	}
	return &OpenAICompatible{BaseURL: strings.TrimRight(u.String(), "/"), APIKey: apiKey, Model: model, Dimensions: dimensions, BatchSize: batchSize, HTTP: &http.Client{Timeout: time.Minute}}, nil
}

func (e *OpenAICompatible) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if e == nil || e.HTTP == nil || e.BaseURL == "" || e.Model == "" || e.Dimensions < 1 || e.BatchSize < 1 || e.BatchSize > 128 {
		return nil, errors.New("invalid embedding provider configuration")
	}
	if len(texts) == 0 {
		return nil, errors.New("embedding batch must not be empty")
	}
	for _, text := range texts {
		if strings.TrimSpace(text) == "" || len([]rune(text)) > 20000 {
			return nil, errors.New("embedding text is empty or too long")
		}
	}
	result := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += e.BatchSize {
		end := min(start+e.BatchSize, len(texts))
		batch, err := e.embedBatch(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		result = append(result, batch...)
	}
	return result, nil
}

func (e *OpenAICompatible) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	payload, err := json.Marshal(map[string]any{
		"model": e.Model, "input": texts, "encoding_format": "float", "dimensions": e.Dimensions,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.BaseURL+"/embeddings", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if e.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.APIKey)
	}
	response, err := e.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embedding request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode/100 != 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return nil, fmt.Errorf("embedding provider returned status %d", response.StatusCode)
	}
	var output struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 64<<20)).Decode(&output); err != nil {
		return nil, errors.New("embedding provider returned invalid JSON")
	}
	if len(output.Data) != len(texts) {
		return nil, errors.New("embedding provider returned an unexpected item count")
	}
	sort.Slice(output.Data, func(i, j int) bool { return output.Data[i].Index < output.Data[j].Index })
	result := make([][]float32, len(texts))
	for i, item := range output.Data {
		if item.Index != i || len(item.Embedding) != e.Dimensions {
			return nil, errors.New("embedding provider returned an invalid vector shape")
		}
		result[i] = item.Embedding
	}
	return result, nil
}
