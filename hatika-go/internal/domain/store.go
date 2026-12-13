package domain

import (
	"context"
	"time"
)

// Store is the persistence port, implemented by infrastructure/postgres.
// Methods that touch user data take a tenantID or userID. The exceptions are the
// authentication lookups, which run before the caller is known.
type Store interface {
	// InTx runs fn in one database transaction.
	InTx(ctx context.Context, fn func(tx Store) error) error

	TenantStore
	UserStore
	TokenStore
	ProjectStore
	DeviceStore
	AuditStore
}

type TenantStore interface {
	CreateTenant(ctx context.Context, tenant *Tenant) error
	GetTenant(ctx context.Context, tenantID string) (Tenant, error)
	// LockTenant serialises membership changes within a transaction.
	LockTenant(ctx context.Context, tenantID string) error
	DeleteTenant(ctx context.Context, tenantID string) error
	CreateRole(ctx context.Context, role *Role) error
	ListRoles(ctx context.Context, tenantID string) ([]Role, error)
	GetRoleByName(ctx context.Context, tenantID, name string) (Role, error)
}

type UserStore interface {
	CreateUser(ctx context.Context, user *User) error
	// GetUserByEmail is an authentication lookup.
	GetUserByEmail(ctx context.Context, email string) (User, error)
	// GetActiveUser is an authentication lookup.
	GetActiveUser(ctx context.Context, userID string) (User, error)
	GetMember(ctx context.Context, tenantID, userID string) (User, error)
	ListMembers(ctx context.Context, tenantID string, page PageQuery) ([]User, error)
	CountMembers(ctx context.Context, tenantID string) (int64, error)
	CountMembersWithRole(ctx context.Context, tenantID, roleID string) (int64, error)
	UpdateMemberRole(ctx context.Context, tenantID, userID, roleID string) error
	SoftDeleteMember(ctx context.Context, tenantID, userID string, at time.Time) error
	HardDeleteUser(ctx context.Context, userID string) error
	RecordLoginFailure(ctx context.Context, userID string, now time.Time, maxAttempts int, lockUntil time.Time) error
	ResetLoginFailures(ctx context.Context, userID string) error
}

type TokenStore interface {
	CreateRefreshToken(ctx context.Context, token *RefreshToken) error
	// ConsumeRefreshToken atomically revokes a live token and returns it.
	// ErrNotFound means unknown, expired, already revoked or wrong client.
	ConsumeRefreshToken(ctx context.Context, hash []byte, client ClientType, now time.Time) (RefreshToken, error)
	FindRefreshToken(ctx context.Context, hash []byte) (RefreshToken, error)
	RevokeFamily(ctx context.Context, familyID string, now time.Time) error
	RevokeAllForUser(ctx context.Context, userID string, now time.Time) error
	DeleteExpiredTokens(ctx context.Context, before time.Time) error
}

type ProjectStore interface {
	CreateProject(ctx context.Context, project *Project) error
	GetProject(ctx context.Context, tenantID, projectID string) (Project, error)
	ListProjects(ctx context.Context, tenantID string, filter ProjectFilter, page PageQuery) ([]Project, error)
	ListProjectsCreatedBy(ctx context.Context, tenantID, userID string) ([]Project, error)
	UpdateProject(ctx context.Context, project *Project) error
	SoftDeleteProject(ctx context.Context, tenantID, projectID, actorID string, at time.Time) error
}

type DeviceStore interface {
	// UpsertDevice moves a push token to this user if another account held it.
	UpsertDevice(ctx context.Context, device *Device) error
	ListDevices(ctx context.Context, userID string) ([]Device, error)
}

type AuditStore interface {
	AddAuditEvent(ctx context.Context, event AuditEvent) error
	ListAuditEvents(ctx context.Context, userID string) ([]AuditEvent, error)
}
