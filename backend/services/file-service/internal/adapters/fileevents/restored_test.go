package fileevents

import (
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	domain "go-cloud-storage/backend/services/file-service/internal/domain"
)

func TestRestorePublisherPersistsEventInCallerTransaction(t *testing.T) {
	connection, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: connection, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO `event_outbox`").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	err = db.Transaction(func(tx *gorm.DB) error {
		return (&RestorePublisher{}).QueueRestored(tx, []domain.File{{
			Id: "file-1", UserId: 7, Name: "notes.md", Size: 12, OssObjectKey: "users/7/notes",
		}})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRestorePublisherRejectsInvalidFiles(t *testing.T) {
	err := (&RestorePublisher{}).QueueRestored(&gorm.DB{}, []domain.File{{Id: "folder", UserId: 7, IsDir: true}})
	if err == nil {
		t.Fatal("directory must not produce file.restored event")
	}
}
