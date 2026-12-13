// Package user holds profile, account lifecycle and tenant membership rules.
package user

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
	"hatika-go/internal/pkg/password"
)

type Profile struct {
	User        domain.User
	Tenant      domain.Tenant
	Permissions []domain.Permission
}

// Export is everything stored about one person. Push tokens and secrets are left out.
type Export struct {
	Profile  Profile
	Projects []domain.Project
	Devices  []domain.Device
	Events   []domain.AuditEvent
}

type CreateMemberInput struct {
	Email    string
	Name     string
	Password string
	Role     string
}

type Service struct {
	store  domain.Store
	hasher *password.Hasher
	clock  domain.Clock
}

func New(store domain.Store, hasher *password.Hasher, clock domain.Clock) *Service {
	return &Service{store: store, hasher: hasher, clock: clock}
}

func (s *Service) Me(ctx context.Context, p domain.Principal) (Profile, error) {
	u, err := s.store.GetMember(ctx, p.TenantID, p.UserID)
	if err != nil {
		return Profile{}, err
	}
	tenant, err := s.store.GetTenant(ctx, p.TenantID)
	if err != nil {
		return Profile{}, err
	}
	return Profile{User: u, Tenant: tenant, Permissions: p.Permissions}, nil
}

// Export writes the audit row first: if that fails, nothing is returned.
func (s *Service) Export(ctx context.Context, p domain.Principal, meta domain.RequestMeta) (Export, error) {
	if err := s.audit(ctx, s.store, p, domain.EventDataExported, meta, nil); err != nil {
		return Export{}, err
	}
	var out Export
	var err error
	if out.Profile, err = s.Me(ctx, p); err != nil {
		return Export{}, err
	}
	if out.Projects, err = s.store.ListProjectsCreatedBy(ctx, p.TenantID, p.UserID); err != nil {
		return Export{}, err
	}
	if out.Devices, err = s.store.ListDevices(ctx, p.UserID); err != nil {
		return Export{}, err
	}
	if out.Events, err = s.store.ListAuditEvents(ctx, p.UserID); err != nil {
		return Export{}, err
	}
	return out, nil
}

// DeleteAccount hard deletes the caller. The last member takes the tenant with
// them; the last admin of a tenant with other members must hand over first.
func (s *Service) DeleteAccount(ctx context.Context, p domain.Principal, meta domain.RequestMeta) error {
	return s.store.InTx(ctx, func(tx domain.Store) error {
		if err := tx.LockTenant(ctx, p.TenantID); err != nil {
			return err
		}
		u, err := tx.GetMember(ctx, p.TenantID, p.UserID)
		if err != nil {
			return err
		}
		members, err := tx.CountMembers(ctx, p.TenantID)
		if err != nil {
			return err
		}
		if members > 1 {
			if err := keepOneAdmin(ctx, tx, u); err != nil {
				return err
			}
		}
		if err := s.audit(ctx, tx, p, domain.EventAccountDeleted, meta, nil); err != nil {
			return err
		}
		if err := tx.HardDeleteUser(ctx, p.UserID); err != nil {
			return err
		}
		if members == 1 {
			return tx.DeleteTenant(ctx, p.TenantID)
		}
		return nil
	})
}

func (s *Service) RegisterDevice(ctx context.Context, p domain.Principal, d domain.Device) error {
	d.UserID = p.UserID
	d.LastSeenAt = s.clock.Now()
	return s.store.UpsertDevice(ctx, &d)
}

func (s *Service) ListRoles(ctx context.Context, p domain.Principal) ([]domain.Role, error) {
	return s.store.ListRoles(ctx, p.TenantID)
}

func (s *Service) ListMembers(ctx context.Context, p domain.Principal, page domain.PageQuery) ([]domain.User, error) {
	return s.store.ListMembers(ctx, p.TenantID, page)
}

func (s *Service) CreateMember(ctx context.Context, p domain.Principal, in CreateMemberInput, meta domain.RequestMeta) (domain.User, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return domain.User{}, apperror.Validation(map[string]string{"name": "must not be blank"})
	}
	roleName := in.Role
	if roleName == "" {
		roleName = domain.RoleUser
	}
	role, err := s.assignableRole(ctx, s.store, p, roleName)
	if err != nil {
		return domain.User{}, err
	}
	hash, err := s.hasher.Hash(in.Password)
	if errors.Is(err, password.ErrLength) {
		return domain.User{}, apperror.Validation(map[string]string{"password": err.Error()})
	}
	if err != nil {
		return domain.User{}, err
	}
	now := s.clock.Now()
	u := domain.User{
		ID: uuid.NewString(), TenantID: p.TenantID, Email: domain.NormalizeEmail(in.Email),
		Name: name, PasswordHash: hash, Role: role, CreatedAt: now, UpdatedAt: now,
	}
	err = s.store.InTx(ctx, func(tx domain.Store) error {
		if err := tx.CreateUser(ctx, &u); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, domain.EventUserCreated, meta, map[string]string{"target": u.ID})
	})
	if errors.Is(err, domain.ErrConflict) {
		return domain.User{}, apperror.New(apperror.CodeConflict, "email is already registered")
	}
	return u, err
}

func (s *Service) ChangeRole(ctx context.Context, p domain.Principal, userID, roleName string, meta domain.RequestMeta) (domain.User, error) {
	var out domain.User
	err := s.store.InTx(ctx, func(tx domain.Store) error {
		target, err := s.manageable(ctx, tx, p, userID)
		if err != nil {
			return err
		}
		role, err := s.assignableRole(ctx, tx, p, roleName)
		if err != nil {
			return err
		}
		if role.ID != target.Role.ID {
			if err := keepOneAdmin(ctx, tx, target); err != nil {
				return err
			}
			if err := tx.UpdateMemberRole(ctx, p.TenantID, userID, role.ID); err != nil {
				return err
			}
			target.Role = role
		}
		out = target
		return s.audit(ctx, tx, p, domain.EventRoleChanged, meta, map[string]string{"target": userID, "role": role.Name})
	})
	return out, err
}

// RemoveMember soft deletes another user of the tenant and ends their sessions.
func (s *Service) RemoveMember(ctx context.Context, p domain.Principal, userID string, meta domain.RequestMeta) error {
	return s.store.InTx(ctx, func(tx domain.Store) error {
		target, err := s.manageable(ctx, tx, p, userID)
		if err != nil {
			return err
		}
		if target.ID == p.UserID {
			return apperror.New(apperror.CodeConflict, "use DELETE /api/v1/me to delete your own account")
		}
		if err := keepOneAdmin(ctx, tx, target); err != nil {
			return err
		}
		now := s.clock.Now()
		if err := tx.SoftDeleteMember(ctx, p.TenantID, userID, now); err != nil {
			return err
		}
		if err := tx.RevokeAllForUser(ctx, userID, now); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, domain.EventUserRemoved, meta, map[string]string{"target": userID})
	})
}

// manageable locks the tenant and returns a member the caller may change.
func (s *Service) manageable(ctx context.Context, tx domain.Store, p domain.Principal, userID string) (domain.User, error) {
	if err := tx.LockTenant(ctx, p.TenantID); err != nil {
		return domain.User{}, err
	}
	target, err := tx.GetMember(ctx, p.TenantID, userID)
	if err != nil {
		return domain.User{}, err
	}
	if !p.Covers(target.Role) {
		return domain.User{}, apperror.Forbidden()
	}
	return target, nil
}

func (s *Service) assignableRole(ctx context.Context, store domain.Store, p domain.Principal, name string) (domain.Role, error) {
	role, err := store.GetRoleByName(ctx, p.TenantID, name)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Role{}, apperror.Validation(map[string]string{"role": "unknown role"})
	}
	if err != nil {
		return domain.Role{}, err
	}
	if !p.Covers(role) {
		return domain.Role{}, apperror.Forbidden()
	}
	return role, nil
}

func keepOneAdmin(ctx context.Context, tx domain.Store, u domain.User) error {
	if u.Role.Name != domain.RoleAdmin {
		return nil
	}
	admins, err := tx.CountMembersWithRole(ctx, u.TenantID, u.Role.ID)
	if err != nil {
		return err
	}
	if admins <= 1 {
		return apperror.New(apperror.CodeConflict, "the tenant needs at least one other admin first")
	}
	return nil
}

func (s *Service) audit(ctx context.Context, store domain.Store, p domain.Principal, event string, meta domain.RequestMeta, extra map[string]string) error {
	return store.AddAuditEvent(ctx, domain.AuditEvent{
		TenantID: &p.TenantID, UserID: &p.UserID, Event: event,
		IP: meta.IP, UserAgent: meta.UserAgent, Meta: extra, CreatedAt: s.clock.Now(),
	})
}
