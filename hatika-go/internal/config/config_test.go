package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setProduction(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DATABASE_URL", "postgres://app:pw@db:5432/app?sslmode=require")
	t.Setenv("JWT_SECRET", "Zk3q9vT1mB7xR2pL8nW4cY6dH0sJ5aFgU")
	t.Setenv("TRUSTED_PROXIES", "10.0.0.2")
}

func TestLoadAcceptsAValidProductionConfig(t *testing.T) {
	setProduction(t)
	c, err := Load()
	require.NoError(t, err)
	assert.True(t, c.Production())
	assert.Equal(t, []string{"10.0.0.2"}, c.TrustedProxies)
}

func TestLoadRefusesUnsafeSettings(t *testing.T) {
	cases := map[string]struct{ key, value, want string }{
		"short secret":       {"JWT_SECRET", "short", "at least 32"},
		"placeholder secret": {"JWT_SECRET", "change-me-change-me-change-me-change-me", "placeholder"},
		"no proxies":         {"TRUSTED_PROXIES", " ", "TRUSTED_PROXIES"},
		"plaintext database": {"DATABASE_URL", "postgres://a:b@db/app?sslmode=disable", "sslmode"},
		"wildcard origin":    {"CORS_ALLOWED_ORIGINS", "*", "explicit origins"},
		"zero limit":         {"RATE_LIMIT_IP_BURST", "0", "RATE_LIMIT"},
		"unknown env":        {"APP_ENV", "prod", "APP_ENV"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			setProduction(t)
			t.Setenv(c.key, c.value)
			_, err := Load()
			require.ErrorContains(t, err, c.want)
		})
	}
}

func TestEnvironmentDefaultsToProduction(t *testing.T) {
	setProduction(t)
	t.Setenv("APP_ENV", "")
	c, err := Load()
	require.NoError(t, err)
	assert.True(t, c.Production())
}
