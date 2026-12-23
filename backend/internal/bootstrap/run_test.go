package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResolveModeAndAIEnabled(t *testing.T) {
	t.Setenv("GCS_MODE", "")
	if mode, err := resolveMode(); err != nil || mode != "all" {
		t.Fatalf("default mode=%q err=%v", mode, err)
	}
	for _, want := range []string{"all", "api", "worker"} {
		t.Setenv("GCS_MODE", want)
		if mode, err := resolveMode(); err != nil || mode != want {
			t.Fatalf("mode=%q want=%q err=%v", mode, want, err)
		}
	}
	t.Setenv("GCS_MODE", "invalid")
	if _, err := resolveMode(); err == nil {
		t.Fatal("expected error for invalid GCS_MODE")
	}

	t.Setenv("GCS_AI_ENABLED", "")
	if !resolveAIEnabled() {
		t.Fatal("AI should be enabled by default")
	}
	for _, disabled := range []string{"false", "0", "no", "FALSE"} {
		t.Setenv("GCS_AI_ENABLED", disabled)
		if resolveAIEnabled() {
			t.Fatalf("expected AI disabled for %q", disabled)
		}
	}
}

func TestWrapHTTPHandlerStripsAPIPrefixAndForgedHeaders(t *testing.T) {
	var gotPath, gotUserID, gotAuthUser string
	h := wrapHTTPHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotUserID = r.Header.Get("X-User-ID")
		gotAuthUser = r.Header.Get("X-Auth-User")
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/ai/search", nil)
	req.Header.Set("X-User-ID", "999")
	req.Header.Set("X-Auth-User", "admin")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if gotPath != "/ai/search" {
		t.Fatalf("expected stripped path /ai/search, got %q", gotPath)
	}
	if gotUserID != "" || gotAuthUser != "" {
		t.Fatalf("forged headers were not stripped: userID=%q authUser=%q", gotUserID, gotAuthUser)
	}
}
