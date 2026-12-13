package domain

import "time"

type Tenant struct {
	ID        string
	Name      string
	CreatedAt time.Time
}

type User struct {
	ID               string
	TenantID         string
	Email            string
	Name             string
	PasswordHash     string
	Role             Role
	FailedLoginCount int
	LockedUntil      *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type Project struct {
	ID          string
	TenantID    string
	Name        string
	Code        string
	Description string
	CreatedBy   *string
	UpdatedBy   *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type RefreshToken struct {
	ID          string
	UserID      string
	FamilyID    string
	Hash        []byte
	Client      ClientType
	DeviceModel string
	DeviceOS    string
	ExpiresAt   time.Time
	RevokedAt   *time.Time
	CreatedAt   time.Time
}

type Device struct {
	UserID     string
	DeviceID   string
	Platform   string
	PushToken  string
	LastSeenAt time.Time
}

// Audit events. Never put tokens, passwords or full emails in Meta.
const (
	EventSignup         = "signup"
	EventLogin          = "login"
	EventLoginFailed    = "login_failed"
	EventRefreshFailed  = "refresh_failed"
	EventTokenReuse     = "token_reuse"
	EventLogoutAll      = "logout_all"
	EventAccountDeleted = "account_deleted"
	EventDataExported   = "data_exported"
	EventUserCreated    = "user_created"
	EventRoleChanged    = "role_changed"
	EventUserRemoved    = "user_removed"
)

type AuditEvent struct {
	TenantID  *string
	UserID    *string
	Event     string
	IP        string
	UserAgent string
	Meta      map[string]string
	CreatedAt time.Time
}

// RequestMeta describes the origin of a request, for the audit log.
type RequestMeta struct {
	IP        string
	UserAgent string
}

// Cursor is the position of the last item of a page.
type Cursor struct {
	CreatedAt time.Time
	ID        string
}

type PageQuery struct {
	Limit int
	After *Cursor
}

type ProjectFilter struct {
	Name string
	Code string
}
