package main

import (
	"context"
	"errors"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
)

func TestInventoryProtectsRecycleAndAvatarsAndPendingDeletes(t *testing.T) {
	fileDB, f, _ := sqlmock.New()
	defer fileDB.Close()
	userDB, u, _ := sqlmock.New()
	defer userDB.Close()
	f.ExpectQuery("SELECT oss_object_key, file_url, thumbnail_url FROM file WHERE is_dir = false").WillReturnRows(sqlmock.NewRows([]string{"key", "url", "thumb"}).AddRow("files/1/live.txt", "", "").AddRow("files/1/recycled.png", "", "http://minio/bucket/files/1/recycled_thumb.jpg"))
	u.ExpectQuery("SELECT avatar FROM user").WillReturnRows(sqlmock.NewRows([]string{"avatar"}).AddRow("http://minio/bucket/avatars/1/a.png").AddRow("https://example.com/default.png"))
	f.ExpectQuery("SELECT object_key FROM object_deletion").WillReturnRows(sqlmock.NewRows([]string{"key"}).AddRow("files/1/deleted.txt"))
	u.ExpectQuery("SELECT object_key FROM avatar_deletion").WillReturnRows(sqlmock.NewRows([]string{"key"}).AddRow("avatars/1/old.png"))
	refs, pending, err := inventory(context.Background(), fileDB, userDB, "bucket")
	if err != nil {
		t.Fatal(err)
	}
	if !refs["files/1/recycled.png"] || !refs["avatars/1/a.png"] || !refs["files/1/recycled_thumb.jpg"] || !pending["avatars/1/old.png"] {
		t.Fatalf("refs=%v pending=%v", refs, pending)
	}
	if err = f.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err = u.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestInventoryFailsClosedOnUnavailableOwner(t *testing.T) {
	db, m, _ := sqlmock.New()
	defer db.Close()
	m.ExpectQuery("SELECT").WillReturnError(errors.New("offline"))
	refs, _, err := inventory(context.Background(), db, db, "bucket")
	if err == nil || refs != nil {
		t.Fatal("partial inventory accepted")
	}
}
func TestCandidatesRequireAgeAndStableRepeat(t *testing.T) {
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	objects := []object{{"files/old", 10, "a", old}, {"files/changed", 10, "b", old}, {"files/new", 10, "a", now}, {"files/live", 10, "a", old}, {"files/pending", 10, "a", old}, {"other/key", 10, "a", old}, {"avatars/1/old.png", 10, "a", old}}
	previous := &report{Candidates: []object{{"files/old", 10, "a", old}, {"files/changed", 10, "a", old}}}
	result := classify(objects, map[string]bool{"files/live": true, "files/missing": true, "files/optional_thumb.jpg": false}, map[string]bool{"files/pending": true}, now.Add(-24*time.Hour), previous)
	if len(result.Candidates) != 3 || len(result.Repeated) != 1 || result.Repeated[0].Key != "files/old" || len(result.Missing) != 1 || result.Missing[0] != "files/missing" || len(result.Pending) != 1 {
		t.Fatalf("%+v", result)
	}
}
