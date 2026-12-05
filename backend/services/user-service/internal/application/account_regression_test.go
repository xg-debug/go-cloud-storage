package application

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/textproto"
	"strings"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	driver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"go-cloud-storage/backend/pkg/ports"
	repository "go-cloud-storage/backend/services/user-service/internal/adapters/repository"
	domain "go-cloud-storage/backend/services/user-service/internal/domain"
)

type accountRepo struct {
	repository.UserRepository
	err error
}

func (r accountRepo) GetUserInfoByAccount(string) (*domain.User, error) { return nil, r.err }
func (r accountRepo) EmailExists(string) (bool, error)                  { return false, r.err }
func TestAuthenticationDistinguishesOutage(t *testing.T) {
	outage := errors.New("db unavailable")
	for _, cause := range []error{outage, gorm.ErrRecordNotFound} {
		_, err := (&userService{userRepo: accountRepo{err: cause}}).AuthenticateUser("a", "b")
		expected := cause
		if cause == gorm.ErrRecordNotFound {
			expected = ErrInvalidCredentials
		}
		if !errors.Is(err, expected) {
			t.Fatalf("got %v want %v", err, expected)
		}
	}
}
func TestRegistrationQueriesUserTableAndStopsOnFailure(t *testing.T) {
	db, mock := mockDB(t)
	repo := repository.NewUserRepository(db)
	mock.ExpectQuery("SELECT count\\(\\*\\) FROM `user` WHERE email = \\?").WithArgs("a@example.com").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	s := &userService{db: db, userRepo: repo}
	if err := s.RegisterUser("a@example.com", "Password123", "Password123"); !errors.Is(err, ErrAccountConflict) {
		t.Fatal(err)
	}
	outage := errors.New("db offline")
	mock.ExpectQuery("SELECT count").WithArgs("b@example.com").WillReturnError(outage)
	if err := s.RegisterUser("b@example.com", "Password123", "Password123"); !errors.Is(err, outage) {
		t.Fatal(err)
	}
}
func TestAccountDuplicateWriteIsClassified(t *testing.T) {
	if !errors.Is(accountWriteError(&driver.MySQLError{Number: 1062}), ErrAccountConflict) {
		t.Fatal("duplicate not classified")
	}
	outage := errors.New("outage")
	if accountWriteError(outage) != outage {
		t.Fatal("lost cause")
	}
}
func TestMultipleUsersCanClearPhone(t *testing.T) {
	db, mock := mockDB(t)
	for _, id := range []int{1, 2} {
		s := &userService{db: db, userRepo: userRepoStub{user: &domain.User{Id: id}}}
		mock.ExpectBegin()
		mock.ExpectExec("UPDATE `user` SET `phone`=\\?,`username`=\\? WHERE id = \\?").WithArgs(nil, "name", id).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		if err := s.UpdateUserInfo(id, "name", "  "); err != nil {
			t.Fatal(err)
		}
	}
}

type avatarStorage struct {
	ports.Storage
	keys []string
}

func (s *avatarStorage) PutObjectStream(_ context.Context, key string, _ io.Reader, _ int64, _ string) (int64, error) {
	s.keys = append(s.keys, key)
	return 3, nil
}
func (s *avatarStorage) GenerateObjectURL(key string) string { return "http://minio/bucket/" + key }
func (s *avatarStorage) PresignStoredObjectURL(_ context.Context, u string, _ time.Duration) string {
	return u
}
func TestAvatarFailureDoesNotOverwriteOldObject(t *testing.T) {
	db, mock := mockDB(t)
	storage := &avatarStorage{}
	s := &userService{db: db, minio: storage}
	for i := 0; i < 2; i++ {
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT.*user.*FOR UPDATE").WithArgs(7, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "avatar"}).AddRow(7, "http://minio/bucket/avatars/7.png"))
		mock.ExpectExec("UPDATE.*user.*avatar").WillReturnError(errors.New("write failed"))
		mock.ExpectRollback()
		f := &avatarFile{Reader: strings.NewReader(avatarPNG())}
		_, err := s.UploadAvatar(context.Background(), 7, f, &multipart.FileHeader{Filename: "a.png", Size: 3, Header: textproto.MIMEHeader{}})
		if err == nil {
			t.Fatal("expected database failure")
		}
	}
	if len(storage.keys) != 2 || storage.keys[0] == storage.keys[1] || storage.keys[0] == "avatars/7.png" {
		t.Fatalf("unsafe keys %v", storage.keys)
	}
}

type avatarFile struct{ *strings.Reader }

func (*avatarFile) Close() error { return nil }
func TestAvatarSwitchQueuesOldObjectAtomically(t *testing.T) {
	db, mock := mockDB(t)
	s := &userService{db: db, minio: &avatarStorage{}}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT.*user.*FOR UPDATE").WithArgs(7, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "avatar"}).AddRow(7, "http://minio/bucket/avatars/7.png"))
	mock.ExpectExec("UPDATE.*user.*avatar").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO `avatar_deletion`").WithArgs(sqlmock.AnyArg(), 7, "avatars/7.png", 0, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if _, err := s.UploadAvatar(context.Background(), 7, &avatarFile{strings.NewReader(avatarPNG())}, &multipart.FileHeader{Filename: "a.png", Size: 3}); err != nil {
		t.Fatal(err)
	}
}

func TestAvatarDeletionPreservesCurrentReference(t *testing.T) {
	db, mock := mockDB(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT.*avatar_deletion.*FOR UPDATE SKIP LOCKED").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "object_key"}).AddRow("job", 7, "avatars/7/a.png"))
	mock.ExpectQuery("SELECT.*user").WithArgs(7, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "avatar"}).AddRow(7, "http://minio/bucket/avatars/7/a.png"))
	mock.ExpectExec("DELETE FROM `avatar_deletion`").WithArgs("job").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	// Storage methods are intentionally unimplemented: deleting a referenced object panics.
	done, err := ProcessAvatarDeletion(context.Background(), db, &avatarStorage{})
	if err != nil || !done {
		t.Fatalf("%v %v", done, err)
	}
}
func TestAvatarNamespaceIsolation(t *testing.T) {
	for _, value := range []string{"https://example.com/default.png", "avatars/70.png", "avatars/7/../8.png", "avatars/8/a.png"} {
		if ownedAvatarKey(value, 7) != "" {
			t.Fatal(value)
		}
	}
}

func TestAvatarCleanupQueueFailureRollsBackSwitch(t *testing.T) {
	db, mock := mockDB(t)
	s := &userService{db: db, minio: &avatarStorage{}}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT.*user.*FOR UPDATE").WithArgs(7, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "avatar"}).AddRow(7, "http://minio/bucket/avatars/7.png"))
	mock.ExpectExec("UPDATE.*user.*avatar").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO `avatar_deletion`").WillReturnError(errors.New("queue unavailable"))
	mock.ExpectRollback()
	if _, err := s.UploadAvatar(context.Background(), 7, &avatarFile{strings.NewReader(avatarPNG())}, &multipart.FileHeader{Filename: "a.png", Size: 3}); err == nil {
		t.Fatal("switch succeeded without cleanup intent")
	}
}

type failingAvatarDelete struct{ ports.Storage }

func (failingAvatarDelete) DeleteFile(context.Context, string) error {
	return errors.New("storage offline")
}
func TestAvatarDeletionRetriesStorageFailure(t *testing.T) {
	db, mock := mockDB(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT.*avatar_deletion.*FOR UPDATE SKIP LOCKED").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "object_key"}).AddRow("job", 7, "avatars/7/old.png"))
	mock.ExpectQuery("SELECT.*user").WithArgs(7, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "avatar"}).AddRow(7, "http://minio/bucket/avatars/7/current.png"))
	mock.ExpectExec("UPDATE `avatar_deletion` SET `attempts`=\\?,`next_attempt_at`=\\?").WithArgs(1, sqlmock.AnyArg(), "job").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	done, err := ProcessAvatarDeletion(context.Background(), db, failingAvatarDelete{})
	if err != nil || !done {
		t.Fatalf("%v %v", done, err)
	}
}

func avatarPNG() string {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	return b.String()
}
