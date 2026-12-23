package transport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"go-cloud-storage/backend/pkg/contracts"
	middleware "go-cloud-storage/backend/pkg/httpmiddleware"
	"go-cloud-storage/backend/pkg/utils"
	application "go-cloud-storage/backend/internal/modules/account/application"
	domain "go-cloud-storage/backend/internal/modules/account/domain"
)

type identityStub struct {
	application.IdentityUserService
	passwordHash string
	sessionErr   error
}

func (u *identityStub) AuthenticateUser(account, password string) (*domain.User, error) {
	if account != "user" || password != "password" {
		return nil, application.ErrInvalidCredentials
	}
	return &domain.User{Id: 7, RootFolderId: "root", Password: u.passwordHash}, nil
}

func (u *identityStub) ResolveIdentity(_ context.Context, id int, version string) (application.IdentitySnapshot, error) {
	if u.sessionErr != nil {
		return application.IdentitySnapshot{}, u.sessionErr
	}
	expected := utils.CredentialVersion(u.passwordHash)
	if id != 7 || version != expected {
		return application.IdentitySnapshot{}, application.ErrSessionInvalid
	}
	return application.IdentitySnapshot{CredentialVersion: expected, RootFolderID: "root"}, nil
}

func (u *identityStub) ValidateSession(id int, version string) error {
	_, err := u.ResolveIdentity(context.Background(), id, version)
	return err
}

func (u *identityStub) RootFolderID(int) (string, error) { return "root", nil }

func TestIdentityInProcessAuthAndSessionRevocation(t *testing.T) {
	utils.InitJWTSecret(strings.Repeat("s", 32))
	stub := &identityStub{passwordHash: "hash-that-must-never-cross-http"}
	users := &LocalAuthUsers{Service: stub}

	authenticated, err := users.AuthenticateUser("user", "password")
	if err != nil {
		t.Fatal(err)
	}
	expectedVersion := utils.CredentialVersion(stub.passwordHash)
	if authenticated.SessionVersion != expectedVersion {
		t.Fatal("credential version lost")
	}

	sessions := &memorySessions{}
	_ = sessions.start(context.Background(), 7, "session", "refresh", time.Hour)
	token, err := utils.GenerateAccessToken(7, time.Minute, expectedVersion, "session")
	if err != nil {
		t.Fatal(err)
	}

	protected := gin.New()
	protected.Use(Authenticate(users, sessions))
	protected.GET("/file", func(c *gin.Context) {
		if c.GetInt("userId") != 7 || c.GetString("rootFolderId") != "root" {
			t.Error("unexpected identity in context")
		}
		c.Status(http.StatusNoContent)
	})
	checkLocal := func(expected int) {
		t.Helper()
		req := httptest.NewRequest("GET", "/file", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-User-ID", "999")
		out := httptest.NewRecorder()
		protected.ServeHTTP(out, req)
		if out.Code != expected {
			t.Fatalf("local auth got %d want %d", out.Code, expected)
		}
	}
	checkLocal(http.StatusNoContent)
	stub.sessionErr = errors.New("database offline")
	checkLocal(http.StatusServiceUnavailable)
	if errors.Is(users.ValidateSession(7, expectedVersion), contracts.ErrSessionInvalid) {
		t.Fatal("dependency failure marked invalid")
	}
	stub.sessionErr = nil
	checkLocal(http.StatusNoContent)

	stub.passwordHash = "rotated-password-hash"
	checkLocal(http.StatusUnauthorized)
	if !errors.Is(users.ValidateSession(7, expectedVersion), contracts.ErrSessionInvalid) {
		t.Fatal("revoked session not classified")
	}
}

func TestInvalidAuthorizationNeverFallsBackToCookie(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Basic x")
	req.AddCookie(&http.Cookie{Name: "access_token", Value: "valid-cookie"})
	if _, err := middleware.AccessToken(req); err == nil {
		t.Fatal("invalid authorization bypassed")
	}
}
