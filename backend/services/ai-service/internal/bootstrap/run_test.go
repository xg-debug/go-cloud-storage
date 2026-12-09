package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthHandlerIdentifiesProcessMode(t *testing.T) {
	for _, mode := range []string{"api", "worker"} {
		out := httptest.NewRecorder()
		healthHandler(mode).ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if out.Code != http.StatusOK || !strings.Contains(out.Body.String(), `"mode":"`+mode+`"`) {
			t.Fatalf("mode %s: unexpected health response %d %s", mode, out.Code, out.Body.String())
		}
	}
}

func TestListenPortValidation(t *testing.T) {
	t.Setenv("GCS_SERVER_PORT", "")
	if port, err := listenPort(8089); err != nil || port != 8089 {
		t.Fatalf("default port: %d %v", port, err)
	}
	for _, value := range []string{"0", "65536", "not-a-port"} {
		t.Setenv("GCS_SERVER_PORT", value)
		if _, err := listenPort(8089); err == nil {
			t.Fatalf("expected %q to be rejected", value)
		}
	}
}

func TestProductionEmbeddingRequiresAPIKey(t *testing.T) {
	t.Setenv("GCS_AI_EMBEDDING_PROVIDER", "openai-compatible")
	t.Setenv("GCS_AI_BASE_URL", "https://dashscope.aliyuncs.com/compatible-mode/v1")
	t.Setenv("GCS_AI_EMBEDDING_MODEL", "qwen3.7-text-embedding")
	t.Setenv("GCS_AI_EMBEDDING_BATCH_SIZE", "20")
	t.Setenv("GCS_AI_API_KEY", "")
	if _, _, err := embeddingProvider("prod", 1024); err == nil {
		t.Fatal("production provider accepted an empty API key")
	}
}

func TestChatProviderModesAndValidation(t *testing.T) {
	t.Setenv("GCS_AI_CHAT_PROVIDER", "disabled")
	gen, model, err := chatProvider("prod")
	if err != nil || gen != nil || model != "" {
		t.Fatalf("disabled mode: gen=%v model=%q err=%v", gen, model, err)
	}

	t.Setenv("GCS_AI_CHAT_PROVIDER", "")
	t.Setenv("GCS_AI_EMBEDDING_PROVIDER", "")
	gen, model, err = chatProvider("dev")
	if err != nil || gen == nil || model != "extractive-dev-v1" {
		t.Fatalf("dev default mode: gen=%v model=%q err=%v", gen, model, err)
	}

	t.Setenv("GCS_AI_CHAT_PROVIDER", "openai-compatible")
	t.Setenv("GCS_AI_CHAT_BASE_URL", "https://dashscope.aliyuncs.com/compatible-mode/v1")
	t.Setenv("GCS_AI_CHAT_MODEL", "")
	t.Setenv("GCS_AI_CHAT_API_KEY", "")
	t.Setenv("GCS_AI_API_KEY", "")
	if _, _, err := chatProvider("prod"); err == nil {
		t.Fatal("production chat provider accepted empty API key")
	}
	t.Setenv("GCS_AI_API_KEY", "sk-test")
	gen, model, err = chatProvider("prod")
	if err != nil || gen == nil || model != "qwen-plus" {
		t.Fatalf("prod openai mode: gen=%v model=%q err=%v", gen, model, err)
	}
}
