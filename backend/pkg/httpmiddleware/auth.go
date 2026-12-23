package middleware

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"go-cloud-storage/backend/pkg/utils"
)

// AccessToken extracts the bearer access token from Authorization header, query param (for SSE), or cookie.
func AccessToken(r *http.Request) (string, error) {
	if value := r.Header.Get("Authorization"); value != "" {
		parts := strings.SplitN(value, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
			return "", errors.New("invalid authorization")
		}
		return parts[1], nil
	}
	if value := r.URL.Query().Get("token"); value != "" {
		return value, nil
	}
	cookie, err := r.Cookie("access_token")
	if err != nil {
		return "", err
	}
	return cookie.Value, nil
}

func JWTAuthMiddleware(validateSession func(int, string) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		tokenString := ""
		if authHeader != "" {
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"code":      utils.CodeUnauthorized,
					"message":   "Authorization header format must be 'Bearer <token>'",
					"requestId": utils.GetRequestID(c),
				})
				return
			}
			tokenString = parts[1]
		}

		// EventSource 不支持自定义 header，允许通过 query param 传递 token
		if tokenString == "" {
			tokenString = c.Query("token")
		}
		if tokenString == "" {
			tokenString, _ = c.Cookie("access_token")
		}
		if tokenString == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code":      utils.CodeUnauthorized,
				"message":   "未登录或登录已过期",
				"requestId": utils.GetRequestID(c),
			})
			return
		}

		claims, err := utils.ParseTokenWithType(tokenString, "access")
		if err == nil {
			err = validateSession(claims.UserId, claims.CredentialVersion)
		}
		if err != nil {
			c.SetCookie("access_token", "", -1, "/", "", false, true)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code":      utils.CodeTokenExpired,
				"message":   "令牌无效或已过期",
				"requestId": utils.GetRequestID(c),
			})
			return
		}

		c.Set("userId", int(claims.UserId))
		c.Set("validateSession", func() error {
			if _, err := utils.ParseTokenWithType(tokenString, "access"); err != nil {
				return err
			}
			return validateSession(claims.UserId, claims.CredentialVersion)
		})
		c.Next()
	}
}
