package transport

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"go-cloud-storage/backend/pkg/contracts"
	"go-cloud-storage/backend/pkg/utils"
	application "go-cloud-storage/backend/services/user-service/internal/application"
	domain "go-cloud-storage/backend/services/user-service/internal/domain"
)

type identityStub struct {
	application.IdentityUserService
	err error
}

func (u *identityStub) AuthenticateUser(string, string) (*domain.User, error) {
	return &domain.User{Id: 7, Password: "private-hash", RootFolderId: "root"}, u.err
}
func (u *identityStub) ValidateSession(int, string) error         { return u.err }
func (u *identityStub) RootFolderID(int) (string, error)          { return "root", nil }
func (u *identityStub) RegisterUser(string, string, string) error { return u.err }
func (u *identityStub) ForgotPassword(string) error               { return u.err }
func (u *identityStub) ResetPassword(string, string) error        { return u.err }
func TestUserRPCContract(t *testing.T) {
	utils.InitJWTSecret(strings.Repeat("s", 32))
	u := &identityStub{}
	r := gin.New()
	token := strings.Repeat("t", 32)
	RegisterUserInternal(r, token, u)
	for _, tc := range []struct {
		op   string
		err  error
		code int
	}{{"register", application.ErrInvalidInput, 400}, {"register", application.ErrAccountConflict, 409}, {"register", errors.New("db offline"), 503}, {"reset", application.ErrInvalidInput, 400}, {"reset", errors.New("db offline"), 503}, {"forgot", errors.New("db offline"), 503}, {"authenticate", nil, 200}, {"authenticate", application.ErrInvalidCredentials, 401}, {"authenticate", errors.New("db offline"), 503}, {"session", nil, 200}, {"session", contracts.ErrSessionInvalid, 401}, {"session", errors.New("database offline"), 503}} {
		u.err = tc.err
		req := httptest.NewRequest("POST", "/internal/v1/user/"+tc.op, strings.NewReader(`{"userId":7,"version":"v"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.code || strings.Contains(w.Body.String(), "private-hash") {
			t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
		}
	}
}
