package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"go-cloud-storage/backend/pkg/contracts"
	rpc "go-cloud-storage/backend/pkg/rpc"
	domain "go-cloud-storage/backend/services/file-service/internal/domain"
)

func TestFileRPCPreservesVersionAndObjectWithoutExposingPublicKey(t *testing.T) {
	file := domain.File{Id: "file", UserId: 7, ShareVersion: 3, OssObjectKey: "files/7/key", ParentId: sql.NullString{String: "root", Valid: true}}
	data, err := json.Marshal(fileRecord(file))
	if err != nil {
		t.Fatal(err)
	}
	var remote contracts.FileMetadata
	if err = json.Unmarshal(data, &remote); err != nil {
		t.Fatal(err)
	}
	if remote.Id != file.Id || remote.UserId != 7 || remote.ShareVersion != 3 || remote.OssObjectKey != file.OssObjectKey || remote.ParentId.String != "root" || !remote.ParentId.Valid {
		t.Fatalf("wire fields lost: %+v", remote)
	}
	public, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), file.OssObjectKey) {
		t.Fatal("internal object key leaked in public file JSON")
	}
}

func TestNormalizeExtensionsAndListIndexableValidation(t *testing.T) {
	got := normalizeExtensions([]string{" .PDF ", "txt", "pdf", "", "MD"})
	if len(got) != 3 || got[0] != "pdf" || got[1] != "txt" || got[2] != "md" {
		t.Fatalf("unexpected normalized extensions: %#v", got)
	}

	gin.SetMode(gin.TestMode)
	token := strings.Repeat("s", 32)
	engine := gin.New()
	RegisterFileInternal(engine, token, nil)

	req := httptest.NewRequest(http.MethodPost, rpc.Prefix+"files/list-indexable", bytes.NewBufferString(`{"userId":0,"extensions":["txt"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid userId, got %d", rec.Code)
	}

	reqEmptyExt := httptest.NewRequest(http.MethodPost, rpc.Prefix+"files/list-indexable", bytes.NewBufferString(`{"userId":1,"extensions":[]}`))
	reqEmptyExt.Header.Set("Content-Type", "application/json")
	reqEmptyExt.Header.Set("Authorization", "Bearer "+token)
	recEmptyExt := httptest.NewRecorder()
	engine.ServeHTTP(recEmptyExt, reqEmptyExt)
	if recEmptyExt.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty extensions, got %d", recEmptyExt.Code)
	}
}

func TestSubtreeIDsValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	token := strings.Repeat("s", 32)
	engine := gin.New()
	RegisterFileInternal(engine, token, nil)

	cases := []struct {
		name string
		body string
	}{
		{name: "missing userId", body: `{"userId":0,"folderId":"folder-1"}`},
		{name: "missing folderId", body: `{"userId":1,"folderId":""}`},
		{name: "limit too large", body: `{"userId":1,"folderId":"folder-1","limit":5001}`},
		{name: "too many extensions", body: `{"userId":1,"folderId":"folder-1","extensions":["a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p","q","r","s","t","u"]}`},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, rpc.Prefix+"files/subtree-ids", bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d", tc.name, rec.Code)
		}
	}
}
