package config

import (
	"os"
	"testing"
)

func TestMinioAndProxyEnvironmentBindings(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("go-cloud-storage.dev.yaml", []byte(`server:
  storagePath: /tmp/upload
  allowedOrigins: [http://localhost:8080]
database:
  host: mysql
  dbname: cloudbox
`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GCS_MINIO_ENDPOINT", "minio:9000")
	t.Setenv("GCS_MINIO_BUCKET", "cloudbox-bucket")
	t.Setenv("GCS_DB_NAME", "cloudbox")
	t.Setenv("GCS_TRUSTED_PROXIES", "172.30.0.2")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Minio.Endpoint != "minio:9000" || cfg.Minio.Bucket != "cloudbox-bucket" {
		t.Fatalf("minio env not bound: %+v", cfg.Minio)
	}
	if cfg.Database.DBName != "cloudbox" {
		t.Fatalf("database env not bound: %+v", cfg.Database)
	}
	if len(cfg.Server.TrustedProxies) != 1 || cfg.Server.TrustedProxies[0] != "172.30.0.2" {
		t.Fatal("proxy trust not bound")
	}
	t.Setenv("GCS_TRUSTED_PROXIES", "invalid-proxy")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("invalid proxy accepted")
	}
}
