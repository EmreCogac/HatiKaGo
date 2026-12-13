package httpapi_test

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gojwt "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWebSessionUsesHardenedCookie(t *testing.T) {
	e := newEnv(t)
	body := gin.H{"tenant_name": "Acme", "name": "Ada", "email": "  Ada@Example.com ", "password": testPass}
	// The binding rule rejects surrounding spaces; case is normalised by the usecase.
	body["email"] = "Ada@Example.com"

	res := e.do("POST", "/api/v1/web/auth/register", body, origin())
	require.Equal(t, http.StatusCreated, res.status, "%s", res.body)
	var s session
	res.decode(t, &s)
	assert.Equal(t, "ada@example.com", s.User.Email)
	assert.Equal(t, "admin", s.User.Role)
	assert.Empty(t, s.RefreshToken, "web clients must not see the refresh token")

	c := res.cookie()
	require.NotNil(t, c)
	assert.True(t, c.HttpOnly)
	assert.True(t, c.Secure)
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite)
	assert.Equal(t, "/api/v1/web/auth", c.Path)

	me := e.do("GET", "/api/v1/me", nil, bearer(s.AccessToken))
	require.Equal(t, http.StatusOK, me.status)

	rotated := e.do("POST", "/api/v1/web/auth/refresh", nil, origin(), cookie(c))
	require.Equal(t, http.StatusOK, rotated.status, "%s", rotated.body)
	assert.NotEqual(t, c.Value, rotated.cookie().Value)

	out := e.do("POST", "/api/v1/web/auth/logout", nil, origin(), cookie(rotated.cookie()))
	require.Equal(t, http.StatusNoContent, out.status)
	after := e.do("POST", "/api/v1/web/auth/refresh", nil, origin(), cookie(rotated.cookie()))
	assert.Equal(t, http.StatusUnauthorized, after.status)
}

func TestWebAuthRejectsForeignOrigin(t *testing.T) {
	e := newEnv(t)
	body := gin.H{"email": "a@example.com", "password": testPass}
	assert.Equal(t, http.StatusForbidden, e.do("POST", "/api/v1/web/auth/login", body).status)
	res := e.do("POST", "/api/v1/web/auth/login", body, header("Origin", "https://evil.test"))
	assert.Equal(t, http.StatusForbidden, res.status)
	assert.Empty(t, res.header.Get("Access-Control-Allow-Origin"))
}

func TestDuplicateEmailIsRejected(t *testing.T) {
	e := newEnv(t)
	e.register("a@example.com")
	res := e.do("POST", "/api/v1/mobile/auth/register",
		gin.H{"tenant_name": "Other", "name": "B", "email": "A@example.com", "password": testPass})
	assert.Equal(t, http.StatusConflict, res.status)
	assert.Equal(t, 1, count(t, "SELECT count(*) FROM tenants"), "failed registration must leave no tenant behind")
}

func TestLoginFailuresLookTheSameAndLockTheAccount(t *testing.T) {
	e := newEnv(t)
	e.register("a@example.com")
	login := func(email, pass string) response {
		return e.do("POST", "/api/v1/mobile/auth/login", gin.H{"email": email, "password": pass})
	}

	unknown := login("nobody@example.com", testPass).comparable(t)
	for range 5 {
		assert.Equal(t, unknown, login("a@example.com", "wrong password").comparable(t))
	}
	assert.Equal(t, unknown, login("a@example.com", testPass).comparable(t), "locked account")

	e.clock.Advance(16 * time.Minute)
	assert.Equal(t, http.StatusOK, login("a@example.com", testPass).status)
}

func TestRefreshRotationAndReuseDetection(t *testing.T) {
	e := newEnv(t)
	first := e.register("a@example.com")

	res := e.refresh(first.RefreshToken)
	require.Equal(t, http.StatusOK, res.status, "%s", res.body)
	var second session
	res.decode(t, &second)
	require.NotEqual(t, first.RefreshToken, second.RefreshToken)
	assert.Equal(t, 0, count(t, "SELECT count(*) FROM refresh_tokens WHERE token_hash = convert_to(?, 'UTF8')",
		second.RefreshToken), "only the hash may be stored")

	assert.Equal(t, http.StatusUnauthorized, e.refresh(first.RefreshToken).status, "replayed token")
	assert.Equal(t, http.StatusUnauthorized, e.refresh(second.RefreshToken).status, "whole family revoked")
	assert.Positive(t, count(t, "SELECT count(*) FROM audit_log WHERE event = 'token_reuse'"))
}

func TestConcurrentRefreshSucceedsOnce(t *testing.T) {
	e := newEnv(t)
	s := e.register("a@example.com")
	body := []byte(`{"refresh_token":"` + s.RefreshToken + `"}`)

	var wg sync.WaitGroup
	statuses := make([]int, 6)
	for i := range statuses {
		wg.Go(func() {
			statuses[i] = e.serve(newRequest("POST", "/api/v1/mobile/auth/refresh", body, nil)).status
		})
	}
	wg.Wait()

	ok := 0
	for _, status := range statuses {
		if status == http.StatusOK {
			ok++
		} else {
			assert.Equal(t, http.StatusUnauthorized, status)
		}
	}
	assert.Equal(t, 1, ok)
}

func TestRefreshTokenIsBoundToItsClientAndExpires(t *testing.T) {
	e := newEnv(t)
	s := e.register("a@example.com")

	asCookie := &http.Cookie{Name: "refresh_token", Value: s.RefreshToken}
	res := e.do("POST", "/api/v1/web/auth/refresh", nil, origin(), cookie(asCookie))
	assert.Equal(t, http.StatusUnauthorized, res.status, "mobile token on the web endpoint")

	e.clock.Advance(721 * time.Hour)
	assert.Equal(t, http.StatusUnauthorized, e.refresh(s.RefreshToken).status, "expired")
}

func TestLogoutAndLogoutAll(t *testing.T) {
	e := newEnv(t)
	first := e.register("a@example.com")
	second := e.login("a@example.com")

	unknown := e.do("POST", "/api/v1/mobile/auth/logout", gin.H{"refresh_token": "not-a-token"})
	assert.Equal(t, http.StatusNoContent, unknown.status)

	out := e.do("POST", "/api/v1/mobile/auth/logout", gin.H{"refresh_token": first.RefreshToken})
	require.Equal(t, http.StatusNoContent, out.status)
	assert.Equal(t, http.StatusUnauthorized, e.refresh(first.RefreshToken).status)

	all := e.do("POST", "/api/v1/auth/logout-all", nil, bearer(second.AccessToken))
	require.Equal(t, http.StatusNoContent, all.status)
	assert.Equal(t, http.StatusUnauthorized, e.refresh(second.RefreshToken).status)
}

func TestForgedAccessTokensAreRejected(t *testing.T) {
	e := newEnv(t)
	admin := e.register("a@example.com")
	removed := e.member(admin, "b@example.com", "user")
	res := e.do("DELETE", "/api/v1/users/"+removed.User.ID, nil, bearer(admin.AccessToken))
	require.Equal(t, http.StatusNoContent, res.status)

	now := e.clock.Now()
	claims := func(change func(gojwt.MapClaims)) gojwt.MapClaims {
		c := gojwt.MapClaims{
			"iss": "hatikago", "aud": "hatikago-api", "sub": admin.User.ID, "cli": "mobile",
			"exp": now.Add(time.Minute).Unix(), "iat": now.Unix(), "nbf": now.Unix(),
		}
		if change != nil {
			change(c)
		}
		return c
	}
	sign := func(method gojwt.SigningMethod, key any, c gojwt.MapClaims) string {
		token, err := gojwt.NewWithClaims(method, c).SignedString(key)
		require.NoError(t, err)
		return token
	}
	hs256 := func(change func(gojwt.MapClaims)) string {
		return sign(gojwt.SigningMethodHS256, []byte(testSecret), claims(change))
	}
	get := func(token string) response { return e.do("GET", "/api/v1/me", nil, bearer(token)) }

	// The control proves the harness can produce a token that passes.
	require.Equal(t, http.StatusOK, get(hs256(nil)).status)
	rejected := get("garbage").comparable(t)

	forged := map[string]string{
		"alg none":      sign(gojwt.SigningMethodNone, gojwt.UnsafeAllowNoneSignatureType, claims(nil)),
		"alg HS512":     sign(gojwt.SigningMethodHS512, []byte(testSecret), claims(nil)),
		"wrong secret":  sign(gojwt.SigningMethodHS256, []byte("another-secret-another-secret-123456"), claims(nil)),
		"wrong aud":     hs256(func(c gojwt.MapClaims) { c["aud"] = "other" }),
		"wrong iss":     hs256(func(c gojwt.MapClaims) { c["iss"] = "other" }),
		"expired":       hs256(func(c gojwt.MapClaims) { c["exp"] = now.Add(-time.Minute).Unix() }),
		"no exp":        hs256(func(c gojwt.MapClaims) { delete(c, "exp") }),
		"not yet valid": hs256(func(c gojwt.MapClaims) { c["nbf"] = now.Add(time.Hour).Unix() }),
		"no sub":        hs256(func(c gojwt.MapClaims) { delete(c, "sub") }),
		"sql in sub":    hs256(func(c gojwt.MapClaims) { c["sub"] = "1 OR 1=1; --" }),
		"unknown user":  hs256(func(c gojwt.MapClaims) { c["sub"] = uuid.NewString() }),
		"removed user":  hs256(func(c gojwt.MapClaims) { c["sub"] = removed.User.ID }),
		"no client":     hs256(func(c gojwt.MapClaims) { delete(c, "cli") }),
		"refresh token": admin.RefreshToken,
	}
	for name, token := range forged {
		assert.Equal(t, rejected, get(token).comparable(t), name)
	}

	inQuery := e.serve(newRequest("GET", "/api/v1/me?access_token="+hs256(nil), nil, nil))
	assert.Equal(t, http.StatusUnauthorized, inQuery.status, "tokens in the query string are ignored")
}

func TestLogsContainNoSecrets(t *testing.T) {
	e := newEnv(t)
	s := e.register("private-person@example.com")
	s2 := e.login("private-person@example.com")
	e.do("GET", "/api/v1/projects/"+uuid.NewString(), nil, bearer(s2.AccessToken))

	logs := e.logs.String()
	require.Contains(t, logs, `"route":"/api/v1/projects/:id"`)
	for _, secret := range []string{"private-person", testPass, s.AccessToken, s.RefreshToken, s2.AccessToken} {
		assert.NotContains(t, logs, secret)
	}
}
