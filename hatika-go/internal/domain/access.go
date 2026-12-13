package domain

import "slices"

// Permission is a single grant. Roles are collections of permissions, stored per tenant.
type Permission string

const (
	PermProjectsRead   Permission = "projects.read"
	PermProjectsWrite  Permission = "projects.write"
	PermProjectsDelete Permission = "projects.delete"
	PermUsersRead      Permission = "users.read"
	PermUsersManage    Permission = "users.manage"
	PermRolesRead      Permission = "roles.read"
)

const (
	RoleAdmin = "admin"
	// RoleUser is the least privileged role and the default for new members.
	RoleUser = "user"
)

// DefaultRoles are created for every new tenant. Add your own permissions here.
func DefaultRoles() map[string][]Permission {
	return map[string][]Permission{
		RoleAdmin: {
			PermProjectsRead, PermProjectsWrite, PermProjectsDelete,
			PermUsersRead, PermUsersManage, PermRolesRead,
		},
		RoleUser: {PermProjectsRead, PermProjectsWrite},
	}
}

type Role struct {
	ID          string
	TenantID    string
	Name        string
	Permissions []Permission
}

// ClientType tells which token transport a session uses.
type ClientType string

const (
	ClientWeb    ClientType = "web"
	ClientMobile ClientType = "mobile"
)

// Principal is the authenticated caller. It is always loaded from the database.
type Principal struct {
	UserID      string
	TenantID    string
	Client      ClientType
	Permissions []Permission
}

func (p Principal) Can(perm Permission) bool {
	return slices.Contains(p.Permissions, perm)
}

// Covers reports whether the caller holds every permission of the role.
// Nobody may grant, change or remove more than they have themselves.
func (p Principal) Covers(role Role) bool {
	for _, perm := range role.Permissions {
		if !p.Can(perm) {
			return false
		}
	}
	return true
}
