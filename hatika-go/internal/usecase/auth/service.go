// Package auth holds registration, login and session rules.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
	"hatika-go/internal/pkg/password"
)

const (
	maxLoginAttempts = 5
	lockoutDuration  = 15 * time.Minute
	// Expired refresh tokens are kept this long before the cleanup deletes them.
	expiredTokenRetention = 7 * 24 * time.Hour
)

type AccessTokens interface {
	Issue(userID string, client domain.ClientType) (string, time.Duration, error)
	Parse(token string) (string, domain.ClientType, error)
}

// ClientInfo describes who is opening or refreshing a session.
type ClientInfo struct {
	domain.RequestMeta
	Client      domain.ClientType
	DeviceModel string
	DeviceOS    string
}

type RegisterInput struct {
	TenantName string
	Name       string
	Email      string
	Password   string
}

type Session struct {
	User         domain.User
	AccessToken  string
	AccessTTL    time.Duration
	RefreshToken string
	RefreshTTL   time.Duration
}

type Service struct {
	store      domain.Store
	tokens     AccessTokens
	hasher     *password.Hasher
	clock      domain.Clock
	refreshTTL time.Duration
}

func New(store domain.Store, tokens AccessTokens, hasher *password.Hasher, clock domain.Clock, refreshTTL time.Duration) *Service {
	return &Service{store: store, tokens: tokens, hasher: hasher, clock: clock, refreshTTL: refreshTTL}
}

func invalidCredentials() error {
	return apperror.New(apperror.CodeUnauthorized, "invalid email or password")
}

// Register creates a tenant, its default roles and its first admin.
func (s *Service) Register(ctx context.Context, in RegisterInput, info ClientInfo) (Session, error) {
	tenantName, name := strings.TrimSpace(in.TenantName), strings.TrimSpace(in.Name)
	if tenantName == "" || name == "" {
		return Session{}, apperror.Validation(map[string]string{"name": "name and tenant_name must not be blank"})
	}
	hash, err := s.hasher.Hash(in.Password)
	if errors.Is(err, password.ErrLength) {
		return Session{}, apperror.Validation(map[string]string{"password": err.Error()})
	}
	if err != nil {
		return Session{}, err
	}

	var session Session
	err = s.store.InTx(ctx, func(tx domain.Store) error {
		now := s.clock.Now()
		tenant := domain.Tenant{ID: uuid.NewString(), Name: tenantName, CreatedAt: now}
		if err := tx.CreateTenant(ctx, &tenant); err != nil {
			return err
		}
		var admin domain.Role
		for roleName, perms := range domain.DefaultRoles() {
			role := domain.Role{ID: uuid.NewString(), TenantID: tenant.ID, Name: roleName, Permissions: perms}
			if err := tx.CreateRole(ctx, &role); err != nil {
				return err
			}
			if roleName == domain.RoleAdmin {
				admin = role
			}
		}
		user := domain.User{
			ID: uuid.NewString(), TenantID: tenant.ID, Email: domain.NormalizeEmail(in.Email),
			Name: name, PasswordHash: hash, Role: admin, CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.CreateUser(ctx, &user); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, domain.EventSignup, &user, info.RequestMeta); err != nil {
			return err
		}
		session, err = s.open(ctx, tx, user, uuid.NewString(), info)
		return err
	})
	if errors.Is(err, domain.ErrConflict) {
		return Session{}, apperror.New(apperror.CodeConflict, "email is already registered")
	}
	return session, err
}

// Login gives the same answer for an unknown email, a wrong password and a locked account.
func (s *Service) Login(ctx context.Context, email, plain string, info ClientInfo) (Session, error) {
	user, err := s.store.GetUserByEmail(ctx, domain.NormalizeEmail(email))
	if errors.Is(err, domain.ErrNotFound) {
		s.hasher.Burn(plain)
		if err := s.audit(ctx, s.store, domain.EventLoginFailed, nil, info.RequestMeta); err != nil {
			return Session{}, err
		}
		return Session{}, invalidCredentials()
	}
	if err != nil {
		return Session{}, err
	}

	now := s.clock.Now()
	locked := user.LockedUntil != nil && now.Before(*user.LockedUntil)
	matches := s.hasher.Matches(user.PasswordHash, plain)
	if locked || !matches {
		if !locked {
			err := s.store.RecordLoginFailure(ctx, user.ID, now, maxLoginAttempts, now.Add(lockoutDuration))
			if err != nil {
				return Session{}, err
			}
		}
		if err := s.audit(ctx, s.store, domain.EventLoginFailed, &user, info.RequestMeta); err != nil {
			return Session{}, err
		}
		return Session{}, invalidCredentials()
	}

	var session Session
	err = s.store.InTx(ctx, func(tx domain.Store) error {
		if err := tx.ResetLoginFailures(ctx, user.ID); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, domain.EventLogin, &user, info.RequestMeta); err != nil {
			return err
		}
		session, err = s.open(ctx, tx, user, uuid.NewString(), info)
		return err
	})
	return session, err
}

// Refresh rotates a refresh token. Presenting a revoked token again revokes
// the whole family, because one of the two holders is not the legitimate one.
func (s *Service) Refresh(ctx context.Context, raw string, info ClientInfo) (Session, error) {
	hash := hashToken(raw)
	var session Session
	reused := false

	err := s.store.InTx(ctx, func(tx domain.Store) error {
		now := s.clock.Now()
		old, err := tx.ConsumeRefreshToken(ctx, hash, info.Client, now)
		if errors.Is(err, domain.ErrNotFound) {
			existing, err := tx.FindRefreshToken(ctx, hash)
			if errors.Is(err, domain.ErrNotFound) {
				return apperror.Unauthorized()
			}
			if err != nil {
				return err
			}
			if existing.Client != info.Client || existing.RevokedAt == nil {
				return apperror.Unauthorized()
			}
			reused = true
			if err := tx.RevokeFamily(ctx, existing.FamilyID, now); err != nil {
				return err
			}
			// Returning nil commits the revocation; the caller still gets 401.
			return s.audit(ctx, tx, domain.EventTokenReuse, &domain.User{ID: existing.UserID}, info.RequestMeta)
		}
		if err != nil {
			return err
		}
		user, err := tx.GetActiveUser(ctx, old.UserID)
		if errors.Is(err, domain.ErrNotFound) {
			return apperror.Unauthorized()
		}
		if err != nil {
			return err
		}
		session, err = s.open(ctx, tx, user, old.FamilyID, info)
		return err
	})

	var appErr *apperror.Error
	if errors.As(err, &appErr) && appErr.Code == apperror.CodeUnauthorized {
		if auditErr := s.audit(ctx, s.store, domain.EventRefreshFailed, nil, info.RequestMeta); auditErr != nil {
			return Session{}, auditErr
		}
	}
	if err != nil {
		return Session{}, err
	}
	if reused {
		return Session{}, apperror.Unauthorized()
	}
	return session, nil
}

// Logout revokes the token's family. Unknown tokens are a silent no-op so the
// endpoint can't be used to probe.
func (s *Service) Logout(ctx context.Context, raw string, client domain.ClientType) error {
	token, err := s.store.FindRefreshToken(ctx, hashToken(raw))
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if token.Client != client {
		return nil
	}
	return s.store.RevokeFamily(ctx, token.FamilyID, s.clock.Now())
}

// LogoutAll revokes every refresh token. Issued access tokens expire on their own.
func (s *Service) LogoutAll(ctx context.Context, p domain.Principal, meta domain.RequestMeta) error {
	return s.store.InTx(ctx, func(tx domain.Store) error {
		if err := tx.RevokeAllForUser(ctx, p.UserID, s.clock.Now()); err != nil {
			return err
		}
		return s.audit(ctx, tx, domain.EventLogoutAll, &domain.User{ID: p.UserID, TenantID: p.TenantID}, meta)
	})
}

// Authenticate verifies an access token and loads the user and permissions from
// the database, so removed users and role changes take effect immediately.
func (s *Service) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	userID, client, err := s.tokens.Parse(token)
	if err != nil {
		return domain.Principal{}, apperror.Unauthorized()
	}
	user, err := s.store.GetActiveUser(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Principal{}, apperror.Unauthorized()
	}
	if err != nil {
		return domain.Principal{}, err
	}
	return domain.Principal{
		UserID: user.ID, TenantID: user.TenantID, Client: client, Permissions: user.Role.Permissions,
	}, nil
}

// CleanupExpiredTokens keeps the refresh token table from growing forever.
func (s *Service) CleanupExpiredTokens(ctx context.Context) error {
	return s.store.DeleteExpiredTokens(ctx, s.clock.Now().Add(-expiredTokenRetention))
}

func (s *Service) open(ctx context.Context, tx domain.Store, user domain.User, familyID string, info ClientInfo) (Session, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return Session{}, fmt.Errorf("generate refresh token: %w", err)
	}
	raw := base64.RawURLEncoding.EncodeToString(buf)
	now := s.clock.Now()
	err := tx.CreateRefreshToken(ctx, &domain.RefreshToken{
		ID: uuid.NewString(), UserID: user.ID, FamilyID: familyID, Hash: hashToken(raw),
		Client: info.Client, DeviceModel: info.DeviceModel, DeviceOS: info.DeviceOS,
		ExpiresAt: now.Add(s.refreshTTL), CreatedAt: now,
	})
	if err != nil {
		return Session{}, err
	}
	access, ttl, err := s.tokens.Issue(user.ID, info.Client)
	if err != nil {
		return Session{}, err
	}
	return Session{User: user, AccessToken: access, AccessTTL: ttl, RefreshToken: raw, RefreshTTL: s.refreshTTL}, nil
}

func (s *Service) audit(ctx context.Context, store domain.Store, event string, user *domain.User, meta domain.RequestMeta) error {
	e := domain.AuditEvent{Event: event, IP: meta.IP, UserAgent: meta.UserAgent, CreatedAt: s.clock.Now()}
	if user != nil {
		e.UserID = &user.ID
		if user.TenantID != "" {
			e.TenantID = &user.TenantID
		}
	}
	return store.AddAuditEvent(ctx, e)
}

// Refresh tokens are high-entropy and looked up by hash, so SHA-256 is enough.
func hashToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}
