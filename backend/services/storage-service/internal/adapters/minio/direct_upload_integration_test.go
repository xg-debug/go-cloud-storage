package minio

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	miniogo "github.com/minio/minio-go/v7"

	"go-cloud-storage/backend/pkg/config"
)

func TestDirectMultipartUploadIntegration(t *testing.T) {
	endpoint := os.Getenv("GCS_MINIO_INTEGRATION_ENDPOINT")
	accessKey := os.Getenv("GCS_MINIO_INTEGRATION_ACCESS_KEY")
	secretKey := os.Getenv("GCS_MINIO_INTEGRATION_SECRET_KEY")
	if endpoint == "" || accessKey == "" || secretKey == "" {
		t.Skip("set the GCS_MINIO_INTEGRATION_* variables to run the direct multipart upload test")
	}
	bucket := "cloudbox-direct-upload-integration"
	service, err := NewMinioService(&config.MinioConfig{Endpoint: endpoint, PublicEndpoint: endpoint, AccessKeyID: accessKey, SecretAccessKey: secretKey, Bucket: bucket, Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	objectKey := "tests/" + strings.ReplaceAll(t.Name(), "/", "-") + ".txt"
	defer func() { _ = service.DeleteFile(context.Background(), objectKey) }()

	uploadID, err := service.InitiateMultipartUpload(ctx, objectKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.AbortMultipartUpload(context.Background(), objectKey, uploadID) }()
	content := []byte("browser-direct-upload")
	value, err := service.PresignedUploadPartURL(ctx, objectKey, uploadID, 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	preflight, err := http.NewRequestWithContext(ctx, http.MethodOptions, value, nil)
	if err != nil {
		t.Fatal(err)
	}
	preflight.Header.Set("Origin", "http://localhost:8080")
	preflight.Header.Set("Access-Control-Request-Method", http.MethodPut)
	preflight.Header.Set("Access-Control-Request-Headers", "content-type")
	preflightResponse, err := http.DefaultClient.Do(preflight)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, preflightResponse.Body)
	preflightResponse.Body.Close()
	if preflightResponse.StatusCode/100 != 2 || preflightResponse.Header.Get("Access-Control-Allow-Origin") == "" {
		t.Fatalf("CORS preflight status=%d allow-origin=%q", preflightResponse.StatusCode, preflightResponse.Header.Get("Access-Control-Allow-Origin"))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, value, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Origin", "http://localhost:8080")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode/100 != 2 {
		t.Fatalf("direct upload status = %d", response.StatusCode)
	}
	etag := strings.Trim(response.Header.Get("ETag"), `"`)
	if etag == "" {
		t.Fatal("direct upload returned no ETag")
	}
	if !strings.Contains(strings.ToLower(response.Header.Get("Access-Control-Expose-Headers")), "etag") {
		t.Fatalf("ETag is not exposed to the browser: %q", response.Header.Get("Access-Control-Expose-Headers"))
	}
	if _, _, err = service.CompleteMultipartUpload(ctx, objectKey, uploadID, []miniogo.CompletePart{{PartNumber: 1, ETag: etag}}); err != nil {
		t.Fatal(err)
	}
	size, err := service.GetObjectInfo(ctx, objectKey)
	if err != nil || size != int64(len(content)) {
		t.Fatalf("completed object size=%d error=%v", size, err)
	}
}
