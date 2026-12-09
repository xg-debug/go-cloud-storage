package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type OpenAICompatible struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
}

func NewOpenAICompatible(baseURL, apiKey, model string) (*OpenAICompatible, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("chat base URL must be an http(s) URL without credentials or query")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, errors.New("chat model is required")
	}
	return &OpenAICompatible{
		BaseURL: strings.TrimRight(u.String(), "/"),
		APIKey:  apiKey,
		Model:   model,
		HTTP:    &http.Client{Timeout: 90 * time.Second},
	}, nil
}

func (c *OpenAICompatible) Generate(ctx context.Context, request ports.GenerationRequest) (string, error) {
	if c == nil || c.HTTP == nil || c.BaseURL == "" || c.Model == "" {
		return "", errors.New("invalid chat provider configuration")
	}
	prompt := strings.TrimSpace(request.Prompt)
	if prompt == "" {
		return "", errors.New("chat prompt must not be empty")
	}
	maxTokens := request.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 800
	}
	messages := make([]map[string]string, 0, 2)
	if system := strings.TrimSpace(request.System); system != "" {
		messages = append(messages, map[string]string{"role": "system", "content": system})
	}
	messages = append(messages, map[string]string{"role": "user", "content": prompt})

	payload, err := json.Marshal(map[string]any{
		"model":       c.Model,
		"temperature": 0.2,
		"max_tokens":  maxTokens,
		"messages":    messages,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	response, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("chat request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode/100 != 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return "", fmt.Errorf("chat provider returned status %d", response.StatusCode)
	}
	var output struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&output); err != nil {
		return "", errors.New("chat provider returned invalid JSON")
	}
	if len(output.Choices) == 0 {
		return "", errors.New("chat provider returned no choices")
	}
	content := strings.TrimSpace(output.Choices[0].Message.Content)
	if content == "" {
		return "", errors.New("chat provider returned empty content")
	}
	return content, nil
}

var _ ports.TextGenerator = (*OpenAICompatible)(nil)
