// Package httpapi wires the routes and middleware.
package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	swaggerfiles "github.com/swaggo/files"
	ginswagger "github.com/swaggo/gin-swagger"

	"hatika-go/api"
	"hatika-go/internal/config"
	"hatika-go/internal/delivery/http/handler"
	"hatika-go/internal/delivery/http/middleware"
	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
	"hatika-go/internal/usecase/auth"
	"hatika-go/internal/usecase/project"
	"hatika-go/internal/usecase/user"
)

const (
	maxBodyBytes   = 1 << 20
	requestTimeout = 10 * time.Second
)

type Deps struct {
	Config   config.Config
	Logger   *slog.Logger
	Clock    domain.Clock
	Auth     *auth.Service
	Users    *user.Service
	Projects *project.Service
	// Ping reports whether the database is reachable.
	Ping func(context.Context) error
}

// NewRouter builds the engine. The global middleware order matters.
func NewRouter(d Deps) (*gin.Engine, error) {
	cfg := d.Config
	if cfg.Production() {
		gin.SetMode(gin.ReleaseMode)
	}
	useJSONFieldNames()

	r := gin.New()
	r.HandleMethodNotAllowed = true
	// Client IPs are only read from headers set by these proxies.
	if err := r.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}

	limits := cfg.RateLimit
	ipLimit := middleware.NewLimiter(limits.IPPerSecond, limits.IPBurst, d.Clock)
	authLimit := middleware.NewLimiter(limits.AuthPerMinute/60, limits.AuthBurst, d.Clock)
	userLimit := middleware.NewLimiter(limits.UserPerSecond, limits.UserBurst, d.Clock)

	r.Use(
		middleware.Recovery(d.Logger),
		middleware.RequestID(),
		middleware.AccessLog(d.Logger, d.Clock),
		middleware.SecureHeaders(),
		middleware.CORS(cfg.CORSOrigins),
		middleware.BodyLimit(maxBodyBytes),
		middleware.Timeout(requestTimeout),
		ipLimit.ByIP(),
	)
	r.NoRoute(func(c *gin.Context) { middleware.Fail(c, apperror.NotFound()) })
	r.NoMethod(func(c *gin.Context) {
		middleware.Fail(c, apperror.New(apperror.CodeMethodNotAllowed, "method not allowed"))
	})

	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/readyz", func(c *gin.Context) {
		if err := d.Ping(c.Request.Context()); err != nil {
			middleware.Fail(c, apperror.New(apperror.CodeUnavailable, "database is not reachable"))
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	if !cfg.Production() {
		r.GET("/openapi.yaml", func(c *gin.Context) { c.Data(http.StatusOK, "application/yaml", api.Spec) })
		r.GET("/swagger/*any", ginswagger.WrapHandler(swaggerfiles.Handler, ginswagger.URL("/openapi.yaml")))
	}

	v1 := r.Group("/api/v1")
	v1.GET("/config", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"min_app_version": cfg.MinAppVersion})
	})

	versionGate := middleware.AppVersion(cfg.MinAppVersion)

	// Web: refresh token in an httpOnly cookie, so every POST checks the Origin.
	web := handler.NewAuth(d.Auth, domain.ClientWeb)
	webAuth := v1.Group("/web/auth", authLimit.ByIP(), middleware.RequireOrigin(cfg.CORSOrigins))
	webAuth.POST("/register", web.Register)
	webAuth.POST("/login", web.Login)
	webAuth.POST("/refresh", web.Refresh)
	webAuth.POST("/logout", web.Logout)

	// Mobile: refresh token in the body, outdated apps are turned away.
	mobile := handler.NewAuth(d.Auth, domain.ClientMobile)
	mobileAuth := v1.Group("/mobile/auth", authLimit.ByIP(), versionGate)
	mobileAuth.POST("/register", mobile.Register)
	mobileAuth.POST("/login", mobile.Login)
	mobileAuth.POST("/refresh", mobile.Refresh)
	mobileAuth.POST("/logout", mobile.Logout)

	// Everything below needs an access token, from either client type.
	private := v1.Group("", middleware.Authenticate(d.Auth), versionGate, userLimit.ByUser())

	users := handler.NewUser(d.Users)
	private.POST("/auth/logout-all", handler.LogoutAll(d.Auth))
	private.GET("/me", users.Me)
	private.GET("/me/export", users.Export)
	private.DELETE("/me", users.DeleteMe)
	private.PUT("/mobile/devices", middleware.RequireMobile(), users.RegisterDevice)
	private.GET("/roles", middleware.Require(domain.PermRolesRead), users.ListRoles)
	private.GET("/users", middleware.Require(domain.PermUsersRead), users.List)
	private.POST("/users", middleware.Require(domain.PermUsersManage), users.Create)
	private.PUT("/users/:id/role", middleware.Require(domain.PermUsersManage), users.ChangeRole)
	private.DELETE("/users/:id", middleware.Require(domain.PermUsersManage), users.Remove)

	projects := handler.NewProject(d.Projects)
	private.GET("/projects", middleware.Require(domain.PermProjectsRead), projects.List)
	private.POST("/projects", middleware.Require(domain.PermProjectsWrite), projects.Create)
	private.GET("/projects/:id", middleware.Require(domain.PermProjectsRead), projects.Get)
	private.PUT("/projects/:id", middleware.Require(domain.PermProjectsWrite), projects.Update)
	private.DELETE("/projects/:id", middleware.Require(domain.PermProjectsDelete), projects.Delete)

	return r, nil
}

var jsonNames sync.Once

// useJSONFieldNames makes validation errors name fields as clients send them.
func useJSONFieldNames() {
	jsonNames.Do(func() {
		if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
			v.RegisterTagNameFunc(func(f reflect.StructField) string {
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				return name
			})
		}
	})
}
