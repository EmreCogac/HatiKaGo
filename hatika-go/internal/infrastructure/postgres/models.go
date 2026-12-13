package postgres

import (
	"time"

	"hatika-go/internal/domain"
)

type tenantModel struct {
	ID        string `gorm:"primaryKey"`
	Name      string
	CreatedAt time.Time
}

func (tenantModel) TableName() string { return "tenants" }

type roleModel struct {
	ID       string `gorm:"primaryKey"`
	TenantID string
	Name     string
}

func (roleModel) TableName() string { return "roles" }

type rolePermissionModel struct {
	RoleID     string `gorm:"primaryKey"`
	Permission string `gorm:"primaryKey"`
}

func (rolePermissionModel) TableName() string { return "role_permissions" }

type userModel struct {
	ID               string `gorm:"primaryKey"`
	TenantID         string
	RoleID           string
	Email            string
	Name             string
	PasswordHash     string
	FailedLoginCount int
	LockedUntil      *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DeletedAt        *time.Time
}

func (userModel) TableName() string { return "users" }

func (m userModel) toDomain(role domain.Role) domain.User {
	return domain.User{
		ID: m.ID, TenantID: m.TenantID, Email: m.Email, Name: m.Name,
		PasswordHash: m.PasswordHash, Role: role, FailedLoginCount: m.FailedLoginCount,
		LockedUntil: m.LockedUntil, CreatedAt: m.CreatedAt.UTC(), UpdatedAt: m.UpdatedAt.UTC(),
	}
}

type refreshTokenModel struct {
	ID          string `gorm:"primaryKey"`
	UserID      string
	FamilyID    string
	TokenHash   []byte
	Client      string
	DeviceModel string
	DeviceOS    string `gorm:"column:device_os"`
	ExpiresAt   time.Time
	RevokedAt   *time.Time
	CreatedAt   time.Time
}

func (refreshTokenModel) TableName() string { return "refresh_tokens" }

func (m refreshTokenModel) toDomain() domain.RefreshToken {
	return domain.RefreshToken{
		ID: m.ID, UserID: m.UserID, FamilyID: m.FamilyID, Hash: m.TokenHash,
		Client: domain.ClientType(m.Client), DeviceModel: m.DeviceModel, DeviceOS: m.DeviceOS,
		ExpiresAt: m.ExpiresAt, RevokedAt: m.RevokedAt, CreatedAt: m.CreatedAt,
	}
}

type projectModel struct {
	ID          string `gorm:"primaryKey"`
	TenantID    string
	Name        string
	Code        string
	Description string
	CreatedBy   *string
	UpdatedBy   *string
	DeletedBy   *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	DeletedAt   *time.Time
}

func (projectModel) TableName() string { return "projects" }

func (m projectModel) toDomain() domain.Project {
	return domain.Project{
		ID: m.ID, TenantID: m.TenantID, Name: m.Name, Code: m.Code, Description: m.Description,
		CreatedBy: m.CreatedBy, UpdatedBy: m.UpdatedBy,
		CreatedAt: m.CreatedAt.UTC(), UpdatedAt: m.UpdatedAt.UTC(),
	}
}

type deviceModel struct {
	UserID     string `gorm:"primaryKey"`
	DeviceID   string `gorm:"primaryKey"`
	Platform   string
	PushToken  *string
	LastSeenAt time.Time
}

func (deviceModel) TableName() string { return "devices" }

type auditModel struct {
	ID        int64 `gorm:"primaryKey"`
	TenantID  *string
	UserID    *string
	Event     string
	IP        string `gorm:"column:ip"`
	UserAgent string
	Meta      map[string]string `gorm:"serializer:json"`
	CreatedAt time.Time
}

func (auditModel) TableName() string { return "audit_log" }
