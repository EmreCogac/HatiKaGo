package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"hatika-go/api"
	"hatika-go/internal/config"
	httpapi "hatika-go/internal/delivery/http"
	"hatika-go/internal/infrastructure/clock"
	"hatika-go/internal/infrastructure/jwt"
	"hatika-go/internal/infrastructure/postgres"
	"hatika-go/internal/pkg/logger"
	"hatika-go/internal/pkg/password"
	"hatika-go/internal/usecase/auth"
	"hatika-go/internal/usecase/project"
	"hatika-go/internal/usecase/user"
)

const (
	testSecret = "test-only-signing-secret-0123456789abcdef"
	testOrigin = "http://localhost:3000"
	testPass   = "correct horse battery"
)

var (
	adminDB  *gorm.DB // superuser: setup and inspection only
	appDB    *gorm.DB // the non-superuser role from deploy/app-role.sql
	adminURL string
	spec     routers.Router
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("test"), tcpostgres.WithUsername("admin"),
		tcpostgres.WithPassword("admin"), tcpostgres.BasicWaitStrategies())
	if err != nil {
		log.Printf("start postgres (is Docker running?): %v", err)
		return 1
	}
	defer func() { _ = container.Terminate(ctx) }()

	if err := setup(ctx, container); err != nil {
		log.Print(err)
		return 1
	}
	return m.Run()
}

func setup(ctx context.Context, container *tcpostgres.PostgresContainer) error {
	var err error
	if adminURL, err = container.ConnectionString(ctx, "sslmode=disable"); err != nil {
		return err
	}
	if _, err = postgres.Migrate(adminURL, "up"); err != nil {
		return err
	}
	if adminDB, err = postgres.Open(ctx, adminURL, clock.System{}); err != nil {
		return err
	}
	role, err := os.ReadFile("../../../deploy/app-role.sql")
	if err != nil {
		return err
	}
	if err = adminDB.Exec(string(role)).Error; err != nil {
		return fmt.Errorf("create app role: %w", err)
	}
	appURL, err := url.Parse(adminURL)
	if err != nil {
		return err
	}
	appURL.User = url.UserPassword("app", "change-me")
	if appDB, err = postgres.Open(ctx, appURL.String(), clock.System{}); err != nil {
		return err
	}
	doc, err := openapi3.NewLoader().LoadFromData(api.Spec)
	if err != nil {
		return err
	}
	if err = doc.Validate(ctx); err != nil {
		return fmt.Errorf("openapi.yaml: %w", err)
	}
	spec, err = gorillamux.NewRouter(doc)
	return err
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type env struct {
	t      *testing.T
	router *gin.Engine
	clock  *clock.Fake
	logs   *syncBuffer
}

// newEnv starts from an empty database.
func newEnv(t *testing.T, mutate ...func(*config.Config)) *env {
	t.Helper()
	require.NoError(t, adminDB.Exec("TRUNCATE tenants, audit_log CASCADE").Error)

	cfg := config.Config{
		Env: config.EnvDevelopment, Port: 8080, DatabaseURL: adminURL,
		JWT: config.JWT{
			Secret: testSecret, Issuer: "hatikago", Audience: "hatikago-api",
			AccessTTL: 15 * time.Minute, RefreshTTL: 720 * time.Hour,
		},
		CORSOrigins: []string{testOrigin},
		RateLimit: config.RateLimit{
			IPPerSecond: 1e6, IPBurst: 1e6, AuthPerMinute: 6e7, AuthBurst: 1e6,
			UserPerSecond: 1e6, UserBurst: 1e6,
		},
	}
	for _, m := range mutate {
		m(&cfg)
	}

	clk := clock.NewFake(time.Now())
	logs := &syncBuffer{}
	hasher, err := password.NewHasher(bcrypt.MinCost)
	require.NoError(t, err)
	store := postgres.NewStore(appDB)
	tokens := jwt.NewManager([]byte(cfg.JWT.Secret), cfg.JWT.Issuer, cfg.JWT.Audience, cfg.JWT.AccessTTL, clk)

	router, err := httpapi.NewRouter(httpapi.Deps{
		Config: cfg, Logger: logger.New(logs), Clock: clk,
		Auth:     auth.New(store, tokens, hasher, clk, cfg.JWT.RefreshTTL),
		Users:    user.New(store, hasher, clk),
		Projects: project.New(store, clk),
		Ping:     func(context.Context) error { return nil },
	})
	require.NoError(t, err)
	return &env{t: t, router: router, clock: clk, logs: logs}
}

type option func(*http.Request)

func header(key, value string) option { return func(r *http.Request) { r.Header.Set(key, value) } }
func bearer(token string) option      { return header("Authorization", "Bearer "+token) }
func origin() option                  { return header("Origin", testOrigin) }
func cookie(c *http.Cookie) option {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value}) }
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func (r response) decode(t *testing.T, into any) {
	t.Helper()
	require.NoError(t, json.Unmarshal(r.body, into), "body: %s", r.body)
}

// comparable drops the request ID, the only part of an error that may differ.
func (r response) comparable(t *testing.T) string {
	t.Helper()
	var body struct {
		Error map[string]any `json:"error"`
	}
	r.decode(t, &body)
	delete(body.Error, "request_id")
	out, err := json.Marshal(body)
	require.NoError(t, err)
	return fmt.Sprintf("%d %s", r.status, out)
}

func (r response) cookie() *http.Cookie {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == "refresh_token" {
			return c
		}
	}
	return nil
}

func newRequest(method, path string, raw []byte, opts []option) *http.Request {
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if raw != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(req)
	}
	return req
}

func (e *env) serve(req *http.Request) response {
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return response{status: rec.Code, header: rec.Header(), body: rec.Body.Bytes()}
}

// do sends a request and checks the exchange against api/openapi.yaml.
func (e *env) do(method, path string, body any, opts ...option) response {
	e.t.Helper()
	var raw []byte
	switch b := body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	default:
		var err error
		raw, err = json.Marshal(b)
		require.NoError(e.t, err)
	}
	res := e.serve(newRequest(method, path, raw, opts))
	e.conforms(method, path, raw, opts, res)
	return res
}

func (e *env) conforms(method, path string, raw []byte, opts []option, res response) {
	e.t.Helper()
	req := newRequest(method, path, raw, opts)
	route, params, err := spec.FindRoute(req)
	if err != nil {
		require.Contains(e.t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, res.status,
			"%s %s is served but missing from openapi.yaml", method, path)
		return
	}
	options := &openapi3filter.Options{
		AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, IncludeResponseStatus: true,
	}
	input := &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route, Options: options}
	if res.status < 300 {
		require.NoError(e.t, openapi3filter.ValidateRequest(context.Background(), input), "%s %s request", method, path)
	}
	require.NoError(e.t, openapi3filter.ValidateResponse(context.Background(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: input, Status: res.status, Header: res.header,
		Body: io.NopCloser(bytes.NewReader(res.body)), Options: options,
	}), "%s %s response %d: %s", method, path, res.status, res.body)
}

type session struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	User         struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Role  string `json:"role"`
	} `json:"user"`
}

// register creates a new tenant and returns its admin's mobile session.
func (e *env) register(email string) session {
	e.t.Helper()
	res := e.do("POST", "/api/v1/mobile/auth/register", gin.H{
		"tenant_name": "Tenant of " + email, "name": "Admin", "email": email, "password": testPass,
	})
	require.Equal(e.t, http.StatusCreated, res.status, "%s", res.body)
	var s session
	res.decode(e.t, &s)
	return s
}

// member adds a user to the admin's tenant and logs them in.
func (e *env) member(admin session, email, role string) session {
	e.t.Helper()
	res := e.do("POST", "/api/v1/users", gin.H{"email": email, "name": "Member", "password": testPass, "role": role},
		bearer(admin.AccessToken))
	require.Equal(e.t, http.StatusCreated, res.status, "%s", res.body)
	return e.login(email)
}

func (e *env) login(email string) session {
	e.t.Helper()
	res := e.do("POST", "/api/v1/mobile/auth/login", gin.H{"email": email, "password": testPass})
	require.Equal(e.t, http.StatusOK, res.status, "%s", res.body)
	var s session
	res.decode(e.t, &s)
	return s
}

func (e *env) createProject(s session, code string) string {
	e.t.Helper()
	res := e.do("POST", "/api/v1/projects", gin.H{"name": "Project " + code, "code": code}, bearer(s.AccessToken))
	require.Equal(e.t, http.StatusCreated, res.status, "%s", res.body)
	var p struct {
		ID string `json:"id"`
	}
	res.decode(e.t, &p)
	return p.ID
}

func (e *env) refresh(token string) response {
	return e.do("POST", "/api/v1/mobile/auth/refresh", gin.H{"refresh_token": token})
}

func count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, adminDB.Raw(query, args...).Scan(&n).Error)
	return n
}

func contains(haystack []byte, needle string) bool { return strings.Contains(string(haystack), needle) }
