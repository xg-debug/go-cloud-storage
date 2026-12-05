package application

import (
	"context"
	"errors"
	sqlmock "github.com/DATA-DOG/go-sqlmock"
	domain "go-cloud-storage/backend/services/user-service/internal/domain"
	"gorm.io/gorm"
	"testing"
	"time"
)

type resetAccountRepo struct {
	userRepoStub
	err error
}

func (r resetAccountRepo) GetUserInfoByEmail(string) (*domain.User, error) {
	return &domain.User{Id: 7}, r.err
}
func TestForgotAtomicallyQueuesMail(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "queued", true: "rollback"}[fail], func(t *testing.T) {
			db, m := mockDB(t)
			s := &userService{db: db, userRepo: resetAccountRepo{}}
			m.ExpectBegin()
			m.ExpectExec("INSERT INTO `password_reset_token`").WillReturnResult(sqlmock.NewResult(9, 1))
			q := m.ExpectExec("INSERT INTO `reset_email_job`").WithArgs(sqlmock.AnyArg(), 9, 0, false, sqlmock.AnyArg())
			if fail {
				q.WillReturnError(errors.New("queue offline"))
				m.ExpectRollback()
			} else {
				q.WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
			}
			if err := s.ForgotPassword("user@example.test"); (err != nil) != fail {
				t.Fatal(err)
			}
		})
	}
}
func TestForgotDistinguishesMissingAccountFromDependencyFailure(t *testing.T) {
	if err := (&userService{userRepo: resetAccountRepo{err: gorm.ErrRecordNotFound}}).ForgotPassword("missing@example.test"); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("offline")
	if err := (&userService{userRepo: resetAccountRepo{err: cause}}).ForgotPassword("user@example.test"); !errors.Is(err, cause) {
		t.Fatal(err)
	}
}

type mailRecorder struct {
	calls int
	err   error
}

func (s *mailRecorder) SendResetPasswordEmail(string, string) error { s.calls++; return s.err }
func TestResetEmailDeliveryLeaseAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		attempt int
		used    bool
		expired bool
		sendErr error
	}{
		{name: "success after restart", attempt: 1}, {name: "temporary SMTP failure", sendErr: errors.New("SMTP down")}, {name: "exhausted", attempt: 5, sendErr: errors.New("SMTP down")}, {name: "used token", used: true}, {name: "expired token", expired: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, m := mockDB(t)
			mail := &mailRecorder{err: tc.sendErr}
			m.ExpectBegin()
			m.ExpectQuery("SELECT.*reset_email_job.*FOR UPDATE SKIP LOCKED").WillReturnRows(sqlmock.NewRows([]string{"id", "token_id", "attempts"}).AddRow("job", 9, tc.attempt))
			expiry := time.Now().Add(time.Hour)
			if tc.expired {
				expiry = time.Now().Add(-time.Hour)
			}
			m.ExpectQuery("SELECT.*password_reset_token").WithArgs(9, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "token", "expires_at", "used"}).AddRow(9, 7, "secret", expiry, tc.used))
			invalid := tc.used || tc.expired
			if invalid {
				m.ExpectExec("UPDATE.*reset_email_job.*failed").WithArgs(true, "job").WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
			} else {
				m.ExpectQuery("SELECT.*user").WithArgs(7, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).AddRow(7, "user@example.test"))
				m.ExpectExec("UPDATE.*reset_email_job.*attempts").WithArgs(tc.attempt+1, sqlmock.AnyArg(), "job").WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
				m.ExpectBegin()
				if tc.sendErr == nil {
					m.ExpectExec("DELETE FROM.*reset_email_job").WithArgs("job", tc.attempt+1).WillReturnResult(sqlmock.NewResult(0, 1))
				} else {
					m.ExpectExec("UPDATE.*reset_email_job.*failed").WithArgs(tc.attempt+1 >= 6, sqlmock.AnyArg(), "job", tc.attempt+1).WillReturnResult(sqlmock.NewResult(0, 1))
				}
				m.ExpectCommit()
			}
			done, err := ProcessResetEmail(context.Background(), db, mail, "https://example.test")
			if !done || err != nil {
				t.Fatalf("%v %v", done, err)
			}
			if invalid && mail.calls != 0 {
				t.Fatal("invalid link sent")
			}
			if !invalid && mail.calls != 1 {
				t.Fatal("no delivery")
			}
		})
	}
}
