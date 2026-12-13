// Package dto defines the request and response bodies. Requests never bind to
// domain or database models, so clients can't set fields like role or tenant.
package dto

import (
	"time"

	"hatika-go/internal/domain"
	"hatika-go/internal/usecase/user"
)

type RegisterRequest struct {
	TenantName  string `json:"tenant_name" binding:"required,max=100"`
	Name        string `json:"name" binding:"required,max=100"`
	Email       string `json:"email" binding:"required,email,max=254"`
	Password    string `json:"password" binding:"required"`
	DeviceModel string `json:"device_model" binding:"max=100"`
	DeviceOS    string `json:"device_os" binding:"max=100"`
}

type LoginRequest struct {
	Email       string `json:"email" binding:"required,max=254"`
	Password    string `json:"password" binding:"required,max=200"`
	DeviceModel string `json:"device_model" binding:"max=100"`
	DeviceOS    string `json:"device_os" binding:"max=100"`
}

type RefreshRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required,max=200"`
	DeviceModel  string `json:"device_model" binding:"max=100"`
	DeviceOS     string `json:"device_os" binding:"max=100"`
}

type ProjectRequest struct {
	Name        string `json:"name" binding:"required,max=200"`
	Code        string `json:"code" binding:"required,max=50"`
	Description string `json:"description" binding:"max=2000"`
}

type CreateUserRequest struct {
	Email    string `json:"email" binding:"required,email,max=254"`
	Name     string `json:"name" binding:"required,max=100"`
	Password string `json:"password" binding:"required"`
	Role     string `json:"role" binding:"max=50"`
}

type ChangeRoleRequest struct {
	Role string `json:"role" binding:"required,max=50"`
}

type DeviceRequest struct {
	DeviceID  string `json:"device_id" binding:"required,max=100"`
	Platform  string `json:"platform" binding:"required,oneof=ios android"`
	PushToken string `json:"push_token" binding:"max=512"`
}

type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

func FromUser(u domain.User) User {
	return User{ID: u.ID, Email: u.Email, Name: u.Name, Role: u.Role.Name, CreatedAt: u.CreatedAt}
}

type Session struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	// Mobile only. Web clients get the refresh token in an httpOnly cookie.
	RefreshToken     string `json:"refresh_token,omitempty"`
	RefreshExpiresIn int    `json:"refresh_expires_in,omitempty"`
	User             User   `json:"user"`
}

type Tenant struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Profile struct {
	User        User                `json:"user"`
	Tenant      Tenant              `json:"tenant"`
	Permissions []domain.Permission `json:"permissions"`
}

func FromProfile(p user.Profile) Profile {
	return Profile{
		User:        FromUser(p.User),
		Tenant:      Tenant{ID: p.Tenant.ID, Name: p.Tenant.Name},
		Permissions: Map(p.Permissions, func(perm domain.Permission) domain.Permission { return perm }),
	}
}

type Role struct {
	Name        string              `json:"name"`
	Permissions []domain.Permission `json:"permissions"`
}

type Project struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Code        string    `json:"code"`
	Description string    `json:"description"`
	CreatedBy   *string   `json:"created_by,omitempty"`
	UpdatedBy   *string   `json:"updated_by,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func FromProject(p domain.Project) Project {
	return Project{
		ID: p.ID, Name: p.Name, Code: p.Code, Description: p.Description,
		CreatedBy: p.CreatedBy, UpdatedBy: p.UpdatedBy, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

type Device struct {
	DeviceID   string    `json:"device_id"`
	Platform   string    `json:"platform"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

type AuditEvent struct {
	Event     string    `json:"event"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"user_agent"`
	CreatedAt time.Time `json:"created_at"`
}

type Export struct {
	Profile  Profile      `json:"profile"`
	Projects []Project    `json:"projects"`
	Devices  []Device     `json:"devices"`
	Events   []AuditEvent `json:"events"`
}

func FromExport(e user.Export) Export {
	return Export{
		Profile:  FromProfile(e.Profile),
		Projects: Map(e.Projects, FromProject),
		Devices: Map(e.Devices, func(d domain.Device) Device {
			return Device{DeviceID: d.DeviceID, Platform: d.Platform, LastSeenAt: d.LastSeenAt}
		}),
		Events: Map(e.Events, func(a domain.AuditEvent) AuditEvent {
			return AuditEvent{Event: a.Event, IP: a.IP, UserAgent: a.UserAgent, CreatedAt: a.CreatedAt}
		}),
	}
}

// Page is a cursor-paginated list. NextCursor is empty on the last page.
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor"`
}

// Map converts a slice and never returns nil, so JSON shows [] instead of null.
func Map[A, B any](in []A, f func(A) B) []B {
	out := make([]B, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}
