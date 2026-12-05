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
