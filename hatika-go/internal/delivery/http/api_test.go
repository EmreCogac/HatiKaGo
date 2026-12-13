package httpapi_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hatika-go/internal/config"
	"hatika-go/internal/infrastructure/postgres"
)

type projectPage struct {
	Items []struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	} `json:"items"`
	NextCursor string `json:"next_cursor"`
}

func TestProjectLifecycle(t *testing.T) {
	e := newEnv(t)
	s := e.register("a@example.com")
	auth := bearer(s.AccessToken)
	id := e.createProject(s, "AB-1")

	dup := e.do("POST", "/api/v1/projects", gin.H{"name": "x", "code": "ab-1"}, auth)
	assert.Equal(t, http.StatusConflict, dup.status, "codes are unique ignoring case")

	upd := e.do("PUT", "/api/v1/projects/"+id, gin.H{"name": "Renamed", "code": "AB-1", "description": "d"}, auth)
	require.Equal(t, http.StatusOK, upd.status, "%s", upd.body)
	assert.True(t, contains(upd.body, `"name":"Renamed"`))

	require.Equal(t, http.StatusNoContent, e.do("DELETE", "/api/v1/projects/"+id, nil, auth).status)
	assert.Equal(t, http.StatusNotFound, e.do("GET", "/api/v1/projects/"+id, nil, auth).status)
	assert.Equal(t, http.StatusNotFound, e.do("DELETE", "/api/v1/projects/"+id, nil, auth).status)
	var page projectPage
	e.do("GET", "/api/v1/projects", nil, auth).decode(t, &page)
	assert.Empty(t, page.Items, "soft deleted projects are hidden")
	assert.Equal(t, 1, count(t, "SELECT count(*) FROM projects WHERE deleted_by IS NOT NULL"))
	e.createProject(s, "AB-1") // the code is free again
}

func TestCursorPaginationAndFilters(t *testing.T) {
	e := newEnv(t)
	s := e.register("a@example.com")
	auth := bearer(s.AccessToken)
	for _, code := range []string{"A-1", "A-2", "A-3", "B_1", "B-2"} {
		e.createProject(s, code) // same fake timestamp: the ID breaks the tie
	}
	list := func(query string) projectPage {
		res := e.do("GET", "/api/v1/projects?"+query, nil, auth)
		require.Equal(t, http.StatusOK, res.status, "%s", res.body)
		var p projectPage
		res.decode(t, &p)
		return p
	}

	seen, cursor, pages := map[string]bool{}, "", 0
	for {
		p := list("limit=2&cursor=" + url.QueryEscape(cursor))
		pages++
		for _, item := range p.Items {
			assert.False(t, seen[item.ID], "duplicate across pages")
			seen[item.ID] = true
		}
		if cursor = p.NextCursor; cursor == "" {
			break
		}
	}
	assert.Len(t, seen, 5)
	assert.Equal(t, 3, pages)

	assert.Len(t, list("code=a-").Items, 3)
	assert.Len(t, list("code=_").Items, 1, "wildcards are matched literally")
	assert.Empty(t, list("name=%25").Items)

	for _, query := range []string{"limit=0", "limit=101", "cursor=garbage"} {
		res := e.serve(newRequest("GET", "/api/v1/projects?"+query, nil, []option{auth}))
		assert.Equal(t, http.StatusUnprocessableEntity, res.status, query)
	}
}

func TestInvalidInput(t *testing.T) {
	e := newEnv(t)
	s := e.register("a@example.com")
	auth := bearer(s.AccessToken)

	cases := []struct {
		name   string
		body   any
		status int
	}{
		{"not json", "{", http.StatusBadRequest},
		{"missing fields", gin.H{}, http.StatusUnprocessableEntity},
		{"blank name", gin.H{"name": "  ", "code": "x"}, http.StatusUnprocessableEntity},
		{"too large", `{"name":"` + strings.Repeat("x", 1<<20) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		assert.Equal(t, c.status, e.do("POST", "/api/v1/projects", c.body, auth).status, c.name)
	}

	res := e.do("POST", "/api/v1/mobile/auth/register", gin.H{
		"tenant_name": "T", "name": "N", "email": "b@example.com", "password": strings.Repeat("é", 37),
	})
	assert.Equal(t, http.StatusUnprocessableEntity, res.status, "limit is 72 bytes, not characters")

	assert.Equal(t, http.StatusNotFound, e.do("GET", "/api/v1/nope", nil).status)
	assert.Equal(t, http.StatusMethodNotAllowed, e.do("PATCH", "/api/v1/projects", nil, auth).status)
}

func TestSystemEndpointsAndHeaders(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/healthz", "/readyz", "/api/v1/config"} {
		res := e.do("GET", path, nil)
		assert.Equal(t, http.StatusOK, res.status, path)
		assert.Equal(t, "nosniff", res.header.Get("X-Content-Type-Options"))
		assert.Equal(t, "DENY", res.header.Get("X-Frame-Options"))
		assert.NotEmpty(t, res.header.Get("Content-Security-Policy"))
		assert.NotEmpty(t, res.header.Get("X-Request-ID"))
	}

	preflight := e.serve(newRequest("OPTIONS", "/api/v1/projects", nil,
		[]option{origin(), header("Access-Control-Request-Method", "GET")}))
	assert.Equal(t, http.StatusNoContent, preflight.status)
	assert.Equal(t, testOrigin, preflight.header.Get("Access-Control-Allow-Origin"))
}

func TestDocsAreOffInProduction(t *testing.T) {
	get := func(e *env, path string) int { return e.serve(newRequest("GET", path, nil, nil)).status }

	dev := newEnv(t)
	assert.Equal(t, http.StatusOK, get(dev, "/openapi.yaml"))
	assert.Equal(t, http.StatusOK, get(dev, "/swagger/index.html"))

	prod := newEnv(t, func(c *config.Config) { c.Env = config.EnvProduction })
	assert.Equal(t, http.StatusNotFound, get(prod, "/openapi.yaml"))
	assert.Equal(t, http.StatusNotFound, get(prod, "/swagger/index.html"))
}

func TestMobileAppVersionGate(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.MinAppVersion = "1.10" })
	body := gin.H{"tenant_name": "T", "name": "N", "email": "a@example.com", "password": testPass}

	for _, version := range []string{"", "1.9", "abc"} {
		res := e.do("POST", "/api/v1/mobile/auth/register", body, header("X-App-Version", version))
		assert.Equal(t, http.StatusUpgradeRequired, res.status, "version %q", version)
	}
	res := e.do("POST", "/api/v1/mobile/auth/register", body, header("X-App-Version", "1.10.0-beta+7"))
	require.Equal(t, http.StatusCreated, res.status, "%s", res.body)
	var s session
	res.decode(t, &s)

	gated := e.do("GET", "/api/v1/me", nil, bearer(s.AccessToken))
	assert.Equal(t, http.StatusUpgradeRequired, gated.status, "mobile sessions stay gated")

	web := e.do("POST", "/api/v1/web/auth/login", gin.H{"email": "a@example.com", "password": testPass}, origin())
	require.Equal(t, http.StatusOK, web.status)
	var ws session
	web.decode(t, &ws)
	assert.Equal(t, http.StatusOK, e.do("GET", "/api/v1/me", nil, bearer(ws.AccessToken)).status)
}

func TestDevicesAreForMobileSessions(t *testing.T) {
	e := newEnv(t)
	alice := e.register("alice@example.com")
	bob := e.register("bob@example.com")
	device := gin.H{"device_id": "phone", "platform": "android", "push_token": "push-1"}

	for _, s := range []session{alice, bob} {
		res := e.do("PUT", "/api/v1/mobile/devices", device, bearer(s.AccessToken))
		require.Equal(t, http.StatusNoContent, res.status, "%s", res.body)
	}
	assert.Equal(t, 1, count(t, "SELECT count(*) FROM devices WHERE push_token = 'push-1'"), "token moves")

	web := e.do("POST", "/api/v1/web/auth/login", gin.H{"email": "alice@example.com", "password": testPass}, origin())
	var ws session
	web.decode(t, &ws)
	res := e.do("PUT", "/api/v1/mobile/devices", device, bearer(ws.AccessToken))
	assert.Equal(t, http.StatusForbidden, res.status)
}

func TestAuthEndpointsAreRateLimited(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.RateLimit.AuthPerMinute, c.RateLimit.AuthBurst = 6, 2 })
	body := gin.H{"email": "a@example.com", "password": testPass}
	login := func() response { return e.do("POST", "/api/v1/mobile/auth/login", body) }

	login()
	login()
	limited := login()
	assert.Equal(t, http.StatusTooManyRequests, limited.status)
	assert.Equal(t, "10", limited.header.Get("Retry-After"))

	spoofed := e.do("POST", "/api/v1/mobile/auth/login", body, header("X-Forwarded-For", "203.0.113.9"))
	assert.Equal(t, http.StatusTooManyRequests, spoofed.status, "untrusted proxy headers are ignored")
}

func TestDatabaseRoleChecksAndMigrations(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, postgres.RejectSuperuser(ctx, appDB))
	require.Error(t, postgres.RejectSuperuser(ctx, adminDB))
	assert.Error(t, appDB.Exec("DELETE FROM audit_log").Error, "audit log is append-only")

	require.NoError(t, adminDB.Exec("CREATE DATABASE migrations_check").Error)
	u, err := url.Parse(adminURL)
	require.NoError(t, err)
	u.Path = "/migrations_check"
	for _, step := range []struct{ command, want string }{
		{"up", "version 1 (dirty: false)"},
		{"down", "no migrations applied"},
		{"up", "version 1 (dirty: false)"},
		{"status", "version 1 (dirty: false)"},
	} {
		got, err := postgres.Migrate(u.String(), step.command)
		require.NoError(t, err, step.command)
		assert.Equal(t, step.want, got, step.command)
	}
}
