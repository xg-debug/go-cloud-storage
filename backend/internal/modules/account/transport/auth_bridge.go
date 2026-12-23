package transport

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	contracts "go-cloud-storage/backend/pkg/contracts"
	middleware "go-cloud-storage/backend/pkg/httpmiddleware"
	"go-cloud-storage/backend/pkg/utils"
	application "go-cloud-storage/backend/internal/modules/account/application"
)

// AccountError carries an HTTP-equivalent status for domain/dependency failures in-process.
type AccountError struct {
	Status int
}

func (e *AccountError) Error() string {
	return http.StatusText(e.Status)
}

func accountErrStatus(err error) int {
	var ae *AccountError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return http.StatusServiceUnavailable
}

// LocalAuthUsers bridges HTTP auth transport directly to account application service in-process.
type LocalAuthUsers struct {
	Service application.IdentityUserService
}

func (u *LocalAuthUsers) AuthenticateUser(account, password string) (*contracts.User, error) {
	if u == nil || u.Service == nil {
		return nil, &AccountError{Status: http.StatusServiceUnavailable}
	}
	user, err := u.Service.AuthenticateUser(account, password)
	if err != nil {
		if errors.Is(err, application.ErrInvalidCredentials) {
			return nil, &AccountError{Status: http.StatusUnauthorized}
		}
		return nil, &AccountError{Status: http.StatusServiceUnavailable}
	}
	version := utils.CredentialVersion(user.Password)
	if version == "" {
		return nil, errors.New("invalid credential version")
	}
	return &contracts.User{
		SessionVersion: version,
		Id:             user.Id,
		Username:       user.Username,
		Email:          user.Email,
		Phone:          user.Phone,
		Avatar:         user.Avatar,
		OpenId:         user.OpenId,
		RegisterTime:   user.RegisterTime,
		RootFolderId:   user.RootFolderId,
	}, nil
}

func (u *LocalAuthUsers) ValidateSession(id int, version string) error {
	if u == nil || u.Service == nil {
		return errors.New("identity service unavailable")
	}
	err := u.Service.ValidateSession(id, version)
	if errors.Is(err, application.ErrSessionInvalid) {
		return contracts.ErrSessionInvalid
	}
	return err
}

func (u *LocalAuthUsers) RegisterUser(email, password, confirm string) error {
	if u == nil || u.Service == nil {
		return &AccountError{Status: http.StatusServiceUnavailable}
	}
	return mapAccountError(u.Service.RegisterUser(email, password, confirm))
}

func (u *LocalAuthUsers) ForgotPassword(email string) error {
	if u == nil || u.Service == nil {
		return &AccountError{Status: http.StatusServiceUnavailable}
	}
	return mapAccountError(u.Service.ForgotPassword(email))
}

func (u *LocalAuthUsers) ResetPassword(token, password string) error {
	if u == nil || u.Service == nil {
		return &AccountError{Status: http.StatusServiceUnavailable}
	}
	return mapAccountError(u.Service.ResetPassword(token, password))
}

// Introspect validates the JWT access token, credential version (cached in Redis when configured),
// and active Redis session in a single path.
func (u *LocalAuthUsers) Introspect(ctx context.Context, token string, sessions sessionStore) (contracts.Identity, int, error) {
	if u == nil || u.Service == nil {
		return contracts.Identity{}, http.StatusServiceUnavailable, errors.New("identity service unavailable")
	}
	if sessions == nil {
		sessions = redisSessions{}
	}
	claims, err := utils.ParseTokenWithType(token, "access")
	if err != nil {
		return contracts.Identity{}, http.StatusUnauthorized, err
	}
	snap, err := u.Service.ResolveIdentity(ctx, claims.UserId, claims.CredentialVersion)
	if err != nil {
		if errors.Is(err, application.ErrSessionInvalid) {
			return contracts.Identity{}, http.StatusUnauthorized, err
		}
		return contracts.Identity{}, http.StatusServiceUnavailable, err
	}
	if err = sessions.validate(ctx, claims.UserId, claims.SessionID, ""); err != nil {
		if errors.Is(err, contracts.ErrSessionInvalid) {
			return contracts.Identity{}, http.StatusUnauthorized, err
		}
		return contracts.Identity{}, http.StatusServiceUnavailable, err
	}
	return contracts.Identity{UserID: claims.UserId, RootID: snap.RootFolderID}, http.StatusOK, nil
}

func mapAccountError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, application.ErrInvalidInput):
		return &AccountError{Status: http.StatusBadRequest}
	case errors.Is(err, application.ErrAccountConflict):
		return &AccountError{Status: http.StatusConflict}
	default:
		return &AccountError{Status: http.StatusServiceUnavailable}
	}
}

// Authenticate validates access tokens in-process for all protected routes.
func Authenticate(users *LocalAuthUsers, stores ...sessionStore) gin.HandlerFunc {
	var sessions sessionStore = redisSessions{}
	if len(stores) > 0 {
		sessions = stores[0]
	}
	return func(c *gin.Context) {
		token, err := middleware.AccessToken(c.Request)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": utils.CodeUnauthorized, "message": "未登录或登录已过期"})
			return
		}
		validate := func() (contracts.Identity, error) {
			identity, status, introspectErr := users.Introspect(c.Request.Context(), token, sessions)
			if introspectErr != nil {
				return contracts.Identity{}, &AccountError{Status: status}
			}
			if identity.UserID <= 0 {
				return contracts.Identity{}, &AccountError{Status: http.StatusUnauthorized}
			}
			return identity, nil
		}
		identity, err := validate()
		if err != nil {
			if accountErrStatus(err) == http.StatusUnauthorized {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"code": utils.CodeTokenExpired, "message": "登录已失效"})
			} else {
				c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "认证服务暂不可用，请稍后重试"})
			}
			return
		}
		c.Set("userId", identity.UserID)
		c.Set("rootFolderId", identity.RootID)
		c.Set("validateSession", func() error { _, vErr := validate(); return vErr })
		c.Next()
	}
}
