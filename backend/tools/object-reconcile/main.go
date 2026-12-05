// object-reconcile is an operator-only, read-only inventory tool. Each database
// connection uses that owner's read-only credentials; no service gains cross-DB access.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"go-cloud-storage/backend/pkg/storagekey"
)

type object struct {
	Key      string    `json:"key"`
	Size     int64     `json:"size"`
	ETag     string    `json:"etag"`
	Modified time.Time `json:"modified"`
}
type report struct {
	Version    int       `json:"version"`
	Endpoint   string    `json:"endpoint"`
	Bucket     string    `json:"bucket"`
	Started    time.Time `json:"started"`
	Completed  time.Time `json:"completed"`
	MinAge     string    `json:"min_age"`
	Scanned    int       `json:"scanned"`
	Candidates []object  `json:"orphan_candidates"`
	Repeated   []object  `json:"repeated_candidates"`
	Missing    []string  `json:"missing_references"`
	Pending    []string  `json:"pending_deletions"`
}

func managed(key string) bool {
	return strings.HasPrefix(key, "files/") || strings.HasPrefix(key, "avatars/")
}
func storedKey(value, bucket string) string {
	u, err := url.Parse(value)
	if err != nil {
		return ""
	}
	if u.Host == "" {
		if managed(value) {
			return value
		}
		return ""
	}
	prefix := "/" + bucket + "/"
	if !strings.HasPrefix(u.Path, prefix) {
		return ""
	}
	key := strings.TrimPrefix(u.Path, prefix)
	if managed(key) {
		return key
	}
	return ""
}
func inventory(ctx context.Context, fileDB, userDB *sql.DB, bucket string) (map[string]bool, map[string]bool, error) {
	refs := map[string]bool{}
	pending := map[string]bool{}
	rows, err := fileDB.QueryContext(ctx, "SELECT oss_object_key, file_url, thumbnail_url FROM file WHERE is_dir = false")
	if err != nil {
		return nil, nil, errors.New("file reference query failed")
	}
	for rows.Next() {
		var key, fileURL, thumb sql.NullString
		if err = rows.Scan(&key, &fileURL, &thumb); err != nil {
			rows.Close()
			return nil, nil, err
		}
		k := key.String
		if k == "" {
			k = storedKey(fileURL.String, bucket)
		}
		if k != "" {
			refs[k] = true
			if _, exists := refs[storagekey.Thumbnail(k)]; !exists {
				refs[storagekey.Thumbnail(k)] = false
			}
		}
		if k = storedKey(thumb.String, bucket); k != "" {
			refs[k] = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	rows, err = userDB.QueryContext(ctx, "SELECT avatar FROM user")
	if err != nil {
		return nil, nil, errors.New("avatar reference query failed")
	}
	for rows.Next() {
		var avatar sql.NullString
		if err = rows.Scan(&avatar); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if k := storedKey(avatar.String, bucket); k != "" {
			refs[k] = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	for _, source := range []struct {
		db    *sql.DB
		query string
	}{{fileDB, "SELECT object_key FROM object_deletion"}, {userDB, "SELECT object_key FROM avatar_deletion"}} {
		rows, err = source.db.QueryContext(ctx, source.query)
		if err != nil {
			return nil, nil, errors.New("pending deletion query failed; apply migrations first")
		}
		for rows.Next() {
			var key string
			if err = rows.Scan(&key); err != nil {
				rows.Close()
				return nil, nil, err
			}
			pending[key] = true
			pending[storagekey.Thumbnail(key)] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, nil, err
		}
	}
	return refs, pending, nil
}
func classify(objects []object, refs, pending map[string]bool, cutoff time.Time, previous *report) report {
	r := report{Version: 1, Scanned: len(objects), Candidates: []object{}, Repeated: []object{}, Missing: []string{}, Pending: []string{}}
	seen := map[string]bool{}
	prior := map[string]object{}
	if previous != nil {
		for _, o := range previous.Candidates {
			prior[o.Key] = o
		}
	}
	for _, o := range objects {
		seen[o.Key] = true
		if _, ok := refs[o.Key]; ok {
			continue
		}
		if pending[o.Key] {
			r.Pending = append(r.Pending, o.Key)
			continue
		}
		if !managed(o.Key) || o.Modified.IsZero() || !o.Modified.Before(cutoff) {
			continue
		}
		r.Candidates = append(r.Candidates, o)
		if old, ok := prior[o.Key]; ok && old.ETag == o.ETag && old.Size == o.Size && old.Modified.Equal(o.Modified) {
			r.Repeated = append(r.Repeated, o)
		}
	}
	for key, required := range refs {
		if required && !seen[key] {
			r.Missing = append(r.Missing, key)
		}
	}
	sort.Strings(r.Missing)
	sort.Strings(r.Pending)
	sort.Slice(r.Candidates, func(i, j int) bool { return r.Candidates[i].Key < r.Candidates[j].Key })
	sort.Slice(r.Repeated, func(i, j int) bool { return r.Repeated[i].Key < r.Repeated[j].Key })
	return r
}
func openDB(env string) (*sql.DB, error) {
	raw := os.Getenv(env)
	if raw == "" {
		return nil, fmt.Errorf("%s required", env)
	}
	cfg, err := driver.ParseDSN(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid %s", env)
	}
	cfg.Timeout = 5 * time.Second
	cfg.ReadTimeout = 30 * time.Second
	cfg.WriteTimeout = 30 * time.Second
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return nil, fmt.Errorf("cannot open %s", env)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
func run() error {
	output := flag.String("output", "object-reconciliation.json", "JSON report path")
	previousPath := flag.String("previous", "", "previous report from the same bucket, at least one grace period earlier")
	minAge := flag.Duration("min-age", 24*time.Hour, "minimum object age / interval between inventories; at least 1h")
	timeout := flag.Duration("timeout", 30*time.Minute, "total inventory deadline")
	flag.Parse()
	if *minAge < time.Hour {
		return errors.New("min-age must be at least 1h")
	}
	endpoint, bucket := os.Getenv("GCS_RECONCILE_MINIO_ENDPOINT"), os.Getenv("GCS_RECONCILE_MINIO_BUCKET")
	if endpoint == "" || bucket == "" || os.Getenv("GCS_RECONCILE_MINIO_ACCESS_KEY") == "" || os.Getenv("GCS_RECONCILE_MINIO_SECRET_KEY") == "" {
		return errors.New("MinIO endpoint, bucket and read-only credentials required")
	}
	var previous *report
	started := time.Now().UTC()
	if *previousPath != "" {
		data, err := os.ReadFile(*previousPath)
		if err != nil {
			return err
		}
		previous = &report{}
		if err = json.Unmarshal(data, previous); err != nil {
			return err
		}
		if previous.Version != 1 || previous.Endpoint != endpoint || previous.Bucket != bucket || previous.Completed.IsZero() || started.Sub(previous.Completed) < *minAge {
			return errors.New("previous report must be complete, from the same endpoint/bucket, and older than min-age")
		}
	}
	fileDB, err := openDB("GCS_RECONCILE_FILE_DSN")
	if err != nil {
		return err
	}
	defer fileDB.Close()
	userDB, err := openDB("GCS_RECONCILE_USER_DSN")
	if err != nil {
		return err
	}
	defer userDB.Close()
	client, err := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(os.Getenv("GCS_RECONCILE_MINIO_ACCESS_KEY"), os.Getenv("GCS_RECONCILE_MINIO_SECRET_KEY"), ""), Secure: os.Getenv("GCS_RECONCILE_MINIO_TLS") != "false"})
	if err != nil {
		return errors.New("invalid MinIO configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	objects := []object{}
	for o := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true}) {
		if o.Err != nil {
			return errors.New("object inventory failed; no report written")
		}
		objects = append(objects, object{o.Key, o.Size, o.ETag, o.LastModified})
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	refs, pending, err := inventory(ctx, fileDB, userDB, bucket)
	if err != nil {
		return err
	}
	r := classify(objects, refs, pending, started.Add(-*minAge), previous)
	r.Endpoint = endpoint
	r.Bucket = bucket
	r.Started = started
	r.Completed = time.Now().UTC()
	r.MinAge = minAge.String()
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(*output), ".reconcile-*.json")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(name, *output); err != nil {
		return err
	}
	fmt.Printf("scanned=%d candidates=%d repeated=%d missing=%d pending=%d; read-only report: %s\n", r.Scanned, len(r.Candidates), len(r.Repeated), len(r.Missing), len(r.Pending), *output)
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
