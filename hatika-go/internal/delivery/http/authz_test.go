package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every route that takes an ID must be listed here. TestRouteGuard fails otherwise.
var scopedRoutes = []struct {
	method, route string
	body          any
}{
	{"GET", "/api/v1/projects/:id", nil},
	{"PUT", "/api/v1/projects/:id", gin.H{"name": "stolen", "code": "STOLEN"}},
	{"DELETE", "/api/v1/projects/:id", nil},
	{"PUT", "/api/v1/users/:id/role", gin.H{"role": "user"}},
	{"DELETE", "/api/v1/users/:id", nil},
}

func TestOtherTenantsAreIndistinguishableFromNothing(t *testing.T) {
	e := newEnv(t)
	alice := e.register("alice@example.com")
	mallory := e.register("mallory@example.com")
	projectID := e.createProject(alice, "SECRET-1")

	for _, r := range scopedRoutes {
		target := projectID
		if strings.HasPrefix(r.route, "/api/v1/users/") {
			target = alice.User.ID
		}
		call := func(id string) string {
			path := strings.Replace(r.route, ":id", id, 1)
			return e.do(r.method, path, r.body, bearer(mallory.AccessToken)).comparable(t)
		}
		missing := call(uuid.NewString())
		assert.True(t, strings.HasPrefix(missing, "404 "), "%s %s: %s", r.method, r.route, missing)
		assert.Equal(t, missing, call(target), "%s %s leaks a foreign ID", r.method, r.route)
		assert.Equal(t, missing, call("not-a-uuid"), "%s %s", r.method, r.route)
	}

	res := e.do("GET", "/api/v1/projects/"+projectID, nil, bearer(alice.AccessToken))
	require.Equal(t, http.StatusOK, res.status)
	assert.True(t, contains(res.body, `"code":"SECRET-1"`), "unchanged: %s", res.body)
	list := e.do("GET", "/api/v1/projects", nil, bearer(mallory.AccessToken))
	assert.True(t, contains(list.body, `"items":[]`), "%s", list.body)
	users := e.do("GET", "/api/v1/users", nil, bearer(mallory.AccessToken))
	assert.False(t, contains(users.body, "alice@"), "%s", users.body)
}

// TestRouteGuard makes sure new endpoints can't ship unprotected or untested.
func TestRouteGuard(t *testing.T) {
	e := newEnv(t)
	public := []string{
		"GET /healthz", "GET /readyz", "GET /openapi.yaml", "GET /swagger/*any", "GET /api/v1/config",
		"POST /api/v1/web/auth/register", "POST /api/v1/web/auth/login",
		"POST /api/v1/web/auth/refresh", "POST /api/v1/web/auth/logout",
		"POST /api/v1/mobile/auth/register", "POST /api/v1/mobile/auth/login",
		"POST /api/v1/mobile/auth/refresh", "POST /api/v1/mobile/auth/logout",
	}
	for _, r := range e.router.Routes() {
		key := r.Method + " " + r.Path
		if slices.Contains(public, key) {
			continue
		}
		path := strings.Replace(r.Path, ":id", uuid.NewString(), 1)
		res := e.serve(newRequest(r.Method, path, nil, nil))
		assert.Equal(t, http.StatusUnauthorized, res.status, "%s must require authentication", key)

		if strings.Contains(r.Path, ":") {
			listed := slices.ContainsFunc(scopedRoutes, func(s struct {
				method, route string
				body          any
			}) bool {
				return s.method == r.Method && s.route == r.Path
			})
			assert.True(t, listed, "%s is missing from scopedRoutes", key)
		}
	}
}

func TestRolePermissions(t *testing.T) {
	e := newEnv(t)
	admin := e.register("admin@example.com")
	member := e.member(admin, "member@example.com", "")
	require.Equal(t, "user", member.User.Role, "default role is the least privileged one")
	projectID := e.createProject(member, "P-1")

	forbidden := []struct{ method, path string }{
		{"DELETE", "/api/v1/projects/" + projectID},
		{"GET", "/api/v1/users"},
		{"GET", "/api/v1/roles"},
		{"DELETE", "/api/v1/users/" + admin.User.ID},
	}
	for _, f := range forbidden {
		res := e.do(f.method, f.path, nil, bearer(member.AccessToken))
		assert.Equal(t, http.StatusForbidden, res.status, "%s %s", f.method, f.path)
	}
	res := e.do("POST", "/api/v1/users",
		gin.H{"email": "x@example.com", "name": "X", "password": testPass, "role": "admin"}, bearer(member.AccessToken))
	assert.Equal(t, http.StatusForbidden, res.status)

	// A role change applies to the token that was issued before it.
	res = e.do("PUT", "/api/v1/users/"+member.User.ID+"/role", gin.H{"role": "admin"}, bearer(admin.AccessToken))
	require.Equal(t, http.StatusOK, res.status, "%s", res.body)
	res = e.do("GET", "/api/v1/roles", nil, bearer(member.AccessToken))
	assert.Equal(t, http.StatusOK, res.status, "%s", res.body)

	res = e.do("PUT", "/api/v1/users/"+member.User.ID+"/role", gin.H{"role": "nope"}, bearer(admin.AccessToken))
	assert.Equal(t, http.StatusUnprocessableEntity, res.status)
}

func TestTenantKeepsAnAdmin(t *testing.T) {
	e := newEnv(t)
	admin := e.register("admin@example.com")
	self := "/api/v1/users/" + admin.User.ID

	demote := e.do("PUT", self+"/role", gin.H{"role": "user"}, bearer(admin.AccessToken))
	assert.Equal(t, http.StatusConflict, demote.status)
	assert.Equal(t, http.StatusConflict, e.do("DELETE", self, nil, bearer(admin.AccessToken)).status)

	member := e.member(admin, "member@example.com", "user")
	leave := e.do("DELETE", "/api/v1/me", nil, bearer(admin.AccessToken))
	assert.Equal(t, http.StatusConflict, leave.status, "last admin with other members")

	res := e.do("DELETE", "/api/v1/users/"+member.User.ID, nil, bearer(admin.AccessToken))
	require.Equal(t, http.StatusNoContent, res.status)
	assert.Equal(t, http.StatusUnauthorized, e.do("GET", "/api/v1/me", nil, bearer(member.AccessToken)).status)
	assert.Equal(t, http.StatusUnauthorized, e.refresh(member.RefreshToken).status)
}

func TestExportAndAccountDeletion(t *testing.T) {
	e := newEnv(t)
	admin := e.register("admin@example.com")
	member := e.member(admin, "member@example.com", "user")
	e.createProject(member, "MINE-1")
	e.createProject(admin, "THEIRS-1")

	res := e.do("GET", "/api/v1/me/export", nil, bearer(member.AccessToken))
	require.Equal(t, http.StatusOK, res.status, "%s", res.body)
	assert.True(t, contains(res.body, "MINE-1"))
	assert.False(t, contains(res.body, "THEIRS-1"))
	assert.False(t, contains(res.body, "password"))
	assert.True(t, contains(res.body, `"event":"data_exported"`))

	require.Equal(t, http.StatusNoContent, e.do("DELETE", "/api/v1/me", nil, bearer(member.AccessToken)).status)
	assert.Equal(t, 0, count(t, "SELECT count(*) FROM users WHERE id = ?", member.User.ID))
	assert.Equal(t, 2, count(t, "SELECT count(*) FROM projects"), "tenant data stays")
	assert.Positive(t, count(t, "SELECT count(*) FROM audit_log WHERE event = 'account_deleted'"))

	require.Equal(t, http.StatusNoContent, e.do("DELETE", "/api/v1/me", nil, bearer(admin.AccessToken)).status)
	assert.Equal(t, 0, count(t, "SELECT count(*) FROM tenants"), "the last member takes the tenant")
	assert.Equal(t, 0, count(t, "SELECT count(*) FROM projects"))
}
