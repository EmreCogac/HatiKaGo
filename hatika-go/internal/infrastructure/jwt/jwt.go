// Package jwt issues and verifies access tokens.
package jwt

import (
	"errors"
	"fmt"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"hatika-go/internal/domain"
)

type claims struct {
	gojwt.RegisteredClaims
	Client domain.ClientType `json:"cli"`
}

type Manager struct {
	secret   []byte
	issuer   string
	audience string
	ttl      time.Duration
	clock    domain.Clock
}

func NewManager(secret []byte, issuer, audience string, ttl time.Duration, clock domain.Clock) *Manager {
	return &Manager{secret: secret, issuer: issuer, audience: audience, ttl: ttl, clock: clock}
}

// Issue signs an access token and returns it with its lifetime.
func (m *Manager) Issue(userID string, client domain.ClientType) (string, time.Duration, error) {
	now := m.clock.Now()
	token := gojwt.NewWithClaims(gojwt.SigningMethodHS256, claims{
		RegisteredClaims: gojwt.RegisteredClaims{
			Issuer:    m.issuer,
			Audience:  gojwt.ClaimStrings{m.audience},
			Subject:   userID,
			ExpiresAt: gojwt.NewNumericDate(now.Add(m.ttl)),
			IssuedAt:  gojwt.NewNumericDate(now),
			NotBefore: gojwt.NewNumericDate(now),
			ID:        uuid.NewString(),
		},
		Client: client,
	})
	signed, err := token.SignedString(m.secret)
	if err != nil {
		return "", 0, fmt.Errorf("sign access token: %w", err)
	}
	return signed, m.ttl, nil
}

// Parse accepts only HS256 tokens with a valid exp, iss, aud and UUID subject.
func (m *Manager) Parse(token string) (string, domain.ClientType, error) {
	var c claims
	_, err := gojwt.ParseWithClaims(token, &c,
		func(*gojwt.Token) (any, error) { return m.secret, nil },
		gojwt.WithValidMethods([]string{gojwt.SigningMethodHS256.Alg()}),
		gojwt.WithIssuer(m.issuer),
		gojwt.WithAudience(m.audience),
		gojwt.WithExpirationRequired(),
		gojwt.WithTimeFunc(m.clock.Now),
	)
	if err != nil {
		return "", "", fmt.Errorf("parse access token: %w", err)
	}
	if len(c.Subject) != 36 || uuid.Validate(c.Subject) != nil {
		return "", "", errors.New("subject is not a UUID")
	}
	if c.Client != domain.ClientWeb && c.Client != domain.ClientMobile {
		return "", "", errors.New("unknown client type")
	}
	return c.Subject, c.Client, nil
}
