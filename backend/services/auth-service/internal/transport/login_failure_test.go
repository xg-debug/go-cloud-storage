package transport

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"go-cloud-storage/backend/pkg/contracts"
	"go-cloud-storage/backend/pkg/rpc"
)

type failedLogin struct {
	LoginUsers
	err error
}

func (s failedLogin) AuthenticateUser(string, string) (*contracts.User, error) { return nil, s.err }
func TestLoginDistinguishesDependenciesFromBadPassword(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{errors.New("network failure"), 503}, {&rpc.RPCError{Status: 503}, 503}, {&rpc.RPCError{Status: 401}, 200}} {
		r := gin.New()
		r.POST("/login", NewLoginController(failedLogin{err: tc.err}).Login)
		req := httptest.NewRequest("POST", "/login", strings.NewReader(`{"account":"a","password":"b"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%v: %d %s", tc.err, w.Code, w.Body.String())
		}
		if tc.status == 200 && !strings.Contains(w.Body.String(), `"code":401`) {
			t.Fatal(w.Body.String())
		}
	}
}

func TestAccountOperationErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		err      error
		httpCode int
		business string
	}{{&rpc.RPCError{Status: 400}, 200, `"code":400`}, {&rpc.RPCError{Status: 409}, 200, `"code":409`}, {&rpc.RPCError{Status: 503}, 503, `"code":503`}, {errors.New("network"), 503, `"code":503`}} {
		r := gin.New()
		r.POST("/account", func(c *gin.Context) { AccountOperationFailure(c, tc.err, "invalid") })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/account", nil))
		if w.Code != tc.httpCode || !strings.Contains(w.Body.String(), tc.business) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}
