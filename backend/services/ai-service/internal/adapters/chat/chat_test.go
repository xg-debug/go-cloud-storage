package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

func TestOpenAICompatibleGenerateSendsAuthAndParsesContent(t *testing.T) {
	var seenAuth string
	var body struct {
		Model    string              `json:"model"`
		Messages []map[string]string `json:"messages"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		seenAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"summary\":\"ok\",\"points\":[\"p1\"]}"}}]}`))
	}))
	defer server.Close()

	client, err := NewOpenAICompatible(server.URL+"/v1", "sk-test", "qwen-plus")
	if err != nil {
		t.Fatal(err)
	}
	got, err := client.Generate(context.Background(), ports.GenerationRequest{System: "sys", Prompt: "hello", MaxTokens: 300})
	if err != nil {
		t.Fatal(err)
	}
	if seenAuth != "Bearer sk-test" || body.Model != "qwen-plus" || len(body.Messages) != 2 {
		t.Fatalf("unexpected request auth=%q body=%+v", seenAuth, body)
	}
	if !strings.Contains(got, `"summary":"ok"`) {
		t.Fatalf("unexpected generated content: %q", got)
	}
}

func TestOpenAICompatibleRejectsErrorAndEmptyContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/err/chat/completions" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"   "}}]}`))
	}))
	defer server.Close()

	errClient, _ := NewOpenAICompatible(server.URL+"/err", "", "m")
	if _, err := errClient.Generate(context.Background(), ports.GenerationRequest{Prompt: "hi"}); err == nil {
		t.Fatal("expected non-2xx error")
	}

	emptyClient, _ := NewOpenAICompatible(server.URL+"/ok", "", "m")
	if _, err := emptyClient.Generate(context.Background(), ports.GenerationRequest{Prompt: "hi"}); err == nil {
		t.Fatal("expected empty content rejection")
	}
}

func TestExtractiveGenerateOutputsValidJSON(t *testing.T) {
	raw, err := (Extractive{}).Generate(context.Background(), ports.GenerationRequest{
		Prompt: "文件名：a.md\n<document>\n[章节: 背景]\n第一条核心信息说明。\n第二条补充细节。\n</document>",
	})
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Summary       string   `json:"summary"`
		Points        []string `json:"points"`
		Tags          []string `json:"tags"`
		SuggestedName string   `json:"suggestedName"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Summary == "" || len(parsed.Points) != 2 || len(parsed.Tags) < 2 || !strings.HasSuffix(parsed.SuggestedName, ".md") {
		t.Fatalf("unexpected extractive output: %+v", parsed)
	}
}
