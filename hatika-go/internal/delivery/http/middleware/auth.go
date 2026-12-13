package middleware

import (
	"context"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
)

type Authenticator interface {
	Authenticate(ctx context.Context, token string) (domain.Principal, error)
}

// Authenticate reads the token from the Authorization header only.
func Authenticate(auth Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok || token == "" {
			Fail(c, apperror.Unauthorized())
			return
		}
		p, err := auth.Authenticate(c.Request.Context(), token)
		if err != nil {
			Fail(c, err)
			return
		}
		c.Set(principalKey, p)
		c.Next()
	}
}

// Require rejects callers whose role lacks the permission.
func Require(perm domain.Permission) gin.HandlerFunc {
	return func(c *gin.Context) {
		if p, ok := Principal(c); !ok || !p.Can(perm) {
			Fail(c, apperror.Forbidden())
			return
		}
		c.Next()
	}
}

// RequireMobile limits a route to sessions opened through the mobile endpoints.
func RequireMobile() gin.HandlerFunc {
	return func(c *gin.Context) {
		if p, ok := Principal(c); !ok || p.Client != domain.ClientMobile {
			Fail(c, apperror.Forbidden())
			return
		}
		c.Next()
	}
}

// AppVersion rejects outdated mobile apps with 426. It applies to the mobile
// auth routes (no principal yet) and to mobile sessions, not to web sessions.
// A missing or unreadable header is rejected too, or the gate could be skipped.
func AppVersion(minimum string) gin.HandlerFunc {
	required, enabled := ParseVersion(minimum)
	return func(c *gin.Context) {
		if p, ok := Principal(c); !enabled || (ok && p.Client != domain.ClientMobile) {
			c.Next()
			return
		}
		got, ok := ParseVersion(c.GetHeader("X-App-Version"))
		if !ok || older(got, required) {
			e := apperror.New(apperror.CodeUpgradeRequired, "please update the app")
			e.Fields = map[string]string{"min_app_version": minimum}
			Fail(c, e)
			return
		}
		c.Next()
	}
}

// ParseVersion reads "1.10.2", ignoring -beta and +build suffixes.
func ParseVersion(s string) ([3]int, bool) {
	var v [3]int
	s, _, _ = strings.Cut(s, "+")
	s, _, _ = strings.Cut(s, "-")
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		return v, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func older(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}
