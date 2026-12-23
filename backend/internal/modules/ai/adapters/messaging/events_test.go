package messaging

import (
	"context"
	"errors"
	"regexp"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	contracts "go-cloud-storage/backend/pkg/contracts"
	ports "go-cloud-storage/backend/pkg/ports"
)

type restoredFileProbe struct {
	calls int
	err   error
}

func (p *restoredFileProbe) Get(context.Context, int, string) (*contracts.FileMetadata, error) {
	p.calls++
	return nil, p.err
}

func TestRestoredEventUsesIndexingFlow(t *testing.T) {
	failure := errors.New("file lookup stopped")
	files := &restoredFileProbe{err: failure}
	event := ports.Event{
		ID: "restore-1", Type: "file.restored.v1", AggregateID: "file-1", UserID: 7,
		Data: map[string]any{"fileId": "file-1", "fileName": "notes.md", "objectKey": "users/7/notes", "size": int64(12)},
	}
	err := FileEventHandler(nil, files)(context.Background(), event)
	if !errors.Is(err, failure) || files.calls != 1 {
		t.Fatalf("restored event did not enter indexing flow: calls=%d err=%v", files.calls, err)
	}
}

func TestDeleteEventQueuesOnlyOlderAIFileVersions(t *testing.T) {
	connection, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: connection, SkipInitializeWithVersion: true}), &gorm.Config{NamingStrategy: schema.NamingStrategy{SingularTable: true}})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO `event_inbox`").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `ai_document` SET `attempts`=?,`last_error_code`=?,`lease_token`=?,`next_attempt_at`=CASE WHEN status IN (?, ?) AND next_attempt_at > ? THEN next_attempt_at ELSE ? END,`status`=?,`updated_at`=? WHERE file_id = ? AND file_version <= ? AND status <> ?")).
		WithArgs(0, "", "", "parsing", "indexing", sqlmock.AnyArg(), sqlmock.AnyArg(), "deleting", sqlmock.AnyArg(), "file-1", int64(2), "deleted").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	event := ports.Event{ID: "delete-2", Type: "file.deleted.v1", Data: map[string]int64{"file-1": 2}}
	if err = FileEventHandler(db, nil)(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
