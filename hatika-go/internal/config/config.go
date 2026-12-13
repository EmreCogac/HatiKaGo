// Package config loads settings from environment variables and validates them.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/spf13/viper"
)

const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

type JWT struct {
	Secret     string
	Issuer     string
	Audience   string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
}

type RateLimit struct {
	IPPerSecond   float64
	IPBurst       int
	AuthPerMinute float64
	AuthBurst     int
	UserPerSecond float64
	UserBurst     int
}

type Config struct {
	Env            string
	Port           int
	DatabaseURL    string
	JWT            JWT
	TrustedProxies []string
	CORSOrigins    []string
	MinAppVersion  string
	RateLimit      RateLimit
}

func (c Config) Production() bool { return c.Env == EnvProduction }

func env() *viper.Viper {
	v := viper.New()
	v.AutomaticEnv()
	// Unset means production, so a missing variable can't relax the checks.
	v.SetDefault("APP_ENV", EnvProduction)
	v.SetDefault("APP_PORT", 8080)
	v.SetDefault("JWT_ISSUER", "hatikago")
	v.SetDefault("JWT_AUDIENCE", "hatikago-api")
	v.SetDefault("JWT_ACCESS_TTL", "15m")
	v.SetDefault("JWT_REFRESH_TTL", "720h")
	v.SetDefault("RATE_LIMIT_IP_PER_SECOND", 20)
	v.SetDefault("RATE_LIMIT_IP_BURST", 40)
	v.SetDefault("RATE_LIMIT_AUTH_PER_MINUTE", 10)
	v.SetDefault("RATE_LIMIT_AUTH_BURST", 10)
	v.SetDefault("RATE_LIMIT_USER_PER_SECOND", 10)
	v.SetDefault("RATE_LIMIT_USER_BURST", 20)
	return v
}

// Port returns APP_PORT for the container healthcheck.
func Port() int { return env().GetInt("APP_PORT") }

// DatabaseURL is all that the migration command needs.
func DatabaseURL() (string, error) {
	u := env().GetString("DATABASE_URL")
	if u == "" {
		return "", errors.New("DATABASE_URL is required")
	}
	return u, nil
}

// Load reads and validates the full configuration.
func Load() (Config, error) {
	v := env()
	c := Config{
		Env:         v.GetString("APP_ENV"),
		Port:        v.GetInt("APP_PORT"),
		DatabaseURL: v.GetString("DATABASE_URL"),
		JWT: JWT{
			Secret:     v.GetString("JWT_SECRET"),
			Issuer:     v.GetString("JWT_ISSUER"),
			Audience:   v.GetString("JWT_AUDIENCE"),
			AccessTTL:  v.GetDuration("JWT_ACCESS_TTL"),
			RefreshTTL: v.GetDuration("JWT_REFRESH_TTL"),
		},
		TrustedProxies: list(v.GetString("TRUSTED_PROXIES")),
		CORSOrigins:    list(v.GetString("CORS_ALLOWED_ORIGINS")),
		MinAppVersion:  v.GetString("MIN_APP_VERSION"),
		RateLimit: RateLimit{
			IPPerSecond:   v.GetFloat64("RATE_LIMIT_IP_PER_SECOND"),
			IPBurst:       v.GetInt("RATE_LIMIT_IP_BURST"),
			AuthPerMinute: v.GetFloat64("RATE_LIMIT_AUTH_PER_MINUTE"),
			AuthBurst:     v.GetInt("RATE_LIMIT_AUTH_BURST"),
			UserPerSecond: v.GetFloat64("RATE_LIMIT_USER_PER_SECOND"),
			UserBurst:     v.GetInt("RATE_LIMIT_USER_BURST"),
		},
	}
	return c, c.Validate()
}

// Validate reports every problem at once.
func (c Config) Validate() error {
	var errs []error
	check := func(ok bool, format string, args ...any) {
		if !ok {
			errs = append(errs, fmt.Errorf(format, args...))
		}
	}

	check(c.Env == EnvDevelopment || c.Env == EnvProduction, "APP_ENV must be development or production")
	check(c.Port > 0 && c.Port < 65536, "APP_PORT must be a valid port")
	check(c.DatabaseURL != "", "DATABASE_URL is required")
	check(len(c.JWT.Secret) >= 32, "JWT_SECRET must be at least 32 characters")
	check(c.JWT.Issuer != "" && c.JWT.Audience != "", "JWT_ISSUER and JWT_AUDIENCE are required")
	check(c.JWT.AccessTTL > 0 && c.JWT.RefreshTTL > 0, "JWT TTLs must be positive durations")
	r := c.RateLimit
	check(r.IPPerSecond > 0 && r.IPBurst > 0 && r.AuthPerMinute > 0 && r.AuthBurst > 0 &&
		r.UserPerSecond > 0 && r.UserBurst > 0, "all RATE_LIMIT_* values must be greater than 0")
	check(!slices.Contains(c.CORSOrigins, "*"), "CORS_ALLOWED_ORIGINS must list explicit origins, not *")

	if c.Production() {
		check(!isPlaceholder(c.JWT.Secret), "JWT_SECRET is still a placeholder")
		check(len(c.TrustedProxies) > 0, "TRUSTED_PROXIES is required in production")
		u, err := url.Parse(c.DatabaseURL)
		check(err == nil && slices.Contains([]string{"require", "verify-ca", "verify-full"}, u.Query().Get("sslmode")),
			"DATABASE_URL must use sslmode=require or stronger in production")
	}
	return errors.Join(errs...)
}

func isPlaceholder(secret string) bool {
	s := strings.ToLower(secret)
	for _, marker := range []string{"change-me", "changeme", "change_me", "your-secret", "placeholder", "example"} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

func list(s string) []string {
	var out []string
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
