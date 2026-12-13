package postgres

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"hatika-go/internal/domain"
)

// All queries use placeholders; values are never concatenated into SQL.

func (s *Store) CreateTenant(ctx context.Context, t *domain.Tenant) error {
	m := tenantModel{ID: t.ID, Name: t.Name, CreatedAt: t.CreatedAt}
	return translate(s.db.WithContext(ctx).Create(&m).Error, "create tenant")
}

func (s *Store) GetTenant(ctx context.Context, tenantID string) (domain.Tenant, error) {
	var m tenantModel
	if err := s.db.WithContext(ctx).Take(&m, "id = ?", tenantID).Error; err != nil {
		return domain.Tenant{}, translate(err, "get tenant")
	}
	return domain.Tenant{ID: m.ID, Name: m.Name, CreatedAt: m.CreatedAt.UTC()}, nil
}

func (s *Store) LockTenant(ctx context.Context, tenantID string) error {
	var m tenantModel
	err := s.db.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&m, "id = ?", tenantID).Error
	return translate(err, "lock tenant")
}

func (s *Store) DeleteTenant(ctx context.Context, tenantID string) error {
	return translate(s.db.WithContext(ctx).Delete(&tenantModel{}, "id = ?", tenantID).Error, "delete tenant")
}

func (s *Store) CreateRole(ctx context.Context, r *domain.Role) error {
	db := s.db.WithContext(ctx)
	if err := db.Create(&roleModel{ID: r.ID, TenantID: r.TenantID, Name: r.Name}).Error; err != nil {
		return translate(err, "create role")
	}
	grants := make([]rolePermissionModel, len(r.Permissions))
	for i, p := range r.Permissions {
		grants[i] = rolePermissionModel{RoleID: r.ID, Permission: string(p)}
	}
	if len(grants) == 0 {
		return nil
	}
	return translate(db.Create(&grants).Error, "grant permissions")
}

// roles loads roles with their permissions, keyed by role ID.
func (s *Store) roles(ctx context.Context, models []roleModel) (map[string]domain.Role, error) {
	out := make(map[string]domain.Role, len(models))
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
		out[m.ID] = domain.Role{ID: m.ID, TenantID: m.TenantID, Name: m.Name}
	}
	var grants []rolePermissionModel
	if err := s.db.WithContext(ctx).Where("role_id IN ?", ids).Order("permission").Find(&grants).Error; err != nil {
		return nil, translate(err, "load permissions")
	}
	for _, g := range grants {
		role := out[g.RoleID]
		role.Permissions = append(role.Permissions, domain.Permission(g.Permission))
		out[g.RoleID] = role
	}
	return out, nil
}

func (s *Store) ListRoles(ctx context.Context, tenantID string) ([]domain.Role, error) {
	var models []roleModel
	if err := s.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("name").Find(&models).Error; err != nil {
		return nil, translate(err, "list roles")
	}
	byID, err := s.roles(ctx, models)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Role, len(models))
	for i, m := range models {
		out[i] = byID[m.ID]
	}
	return out, nil
}

func (s *Store) GetRoleByName(ctx context.Context, tenantID, name string) (domain.Role, error) {
	var m roleModel
	if err := s.db.WithContext(ctx).Take(&m, "tenant_id = ? AND name = ?", tenantID, name).Error; err != nil {
		return domain.Role{}, translate(err, "get role")
	}
	byID, err := s.roles(ctx, []roleModel{m})
	if err != nil {
		return domain.Role{}, err
	}
	return byID[m.ID], nil
}

func (s *Store) CreateUser(ctx context.Context, u *domain.User) error {
	m := userModel{
		ID: u.ID, TenantID: u.TenantID, RoleID: u.Role.ID, Email: u.Email, Name: u.Name,
		PasswordHash: u.PasswordHash, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}
	return translate(s.db.WithContext(ctx).Create(&m).Error, "create user")
}

// users returns the query every user lookup starts from: soft-deleted users are invisible.
func (s *Store) users(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Model(&userModel{}).Where("deleted_at IS NULL")
}

func (s *Store) takeUser(ctx context.Context, query *gorm.DB) (domain.User, error) {
	var m userModel
	if err := query.Take(&m).Error; err != nil {
		return domain.User{}, translate(err, "get user")
	}
	users, err := s.withRoles(ctx, []userModel{m})
	if err != nil {
		return domain.User{}, err
	}
	return users[0], nil
}

func (s *Store) withRoles(ctx context.Context, models []userModel) ([]domain.User, error) {
	roleIDs := make([]string, len(models))
	for i, m := range models {
		roleIDs[i] = m.RoleID
	}
	var roleModels []roleModel
	if err := s.db.WithContext(ctx).Where("id IN ?", roleIDs).Find(&roleModels).Error; err != nil {
		return nil, translate(err, "load roles")
	}
	roles, err := s.roles(ctx, roleModels)
	if err != nil {
		return nil, err
	}
	out := make([]domain.User, len(models))
	for i, m := range models {
		out[i] = m.toDomain(roles[m.RoleID])
	}
	return out, nil
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (domain.User, error) {
	return s.takeUser(ctx, s.users(ctx).Where("lower(email) = ?", email))
}

func (s *Store) GetActiveUser(ctx context.Context, userID string) (domain.User, error) {
	return s.takeUser(ctx, s.users(ctx).Where("id = ?", userID))
}

func (s *Store) GetMember(ctx context.Context, tenantID, userID string) (domain.User, error) {
	return s.takeUser(ctx, s.users(ctx).Where("tenant_id = ? AND id = ?", tenantID, userID))
}

func (s *Store) ListMembers(ctx context.Context, tenantID string, page domain.PageQuery) ([]domain.User, error) {
	var models []userModel
	if err := paginate(s.users(ctx).Where("tenant_id = ?", tenantID), page).Find(&models).Error; err != nil {
		return nil, translate(err, "list users")
	}
	return s.withRoles(ctx, models)
}

func (s *Store) CountMembers(ctx context.Context, tenantID string) (int64, error) {
	var n int64
	err := s.users(ctx).Where("tenant_id = ?", tenantID).Count(&n).Error
	return n, translate(err, "count users")
}

func (s *Store) CountMembersWithRole(ctx context.Context, tenantID, roleID string) (int64, error) {
	var n int64
	err := s.users(ctx).Where("tenant_id = ? AND role_id = ?", tenantID, roleID).Count(&n).Error
	return n, translate(err, "count users by role")
}

func (s *Store) UpdateMemberRole(ctx context.Context, tenantID, userID, roleID string) error {
	return affected(s.users(ctx).Where("tenant_id = ? AND id = ?", tenantID, userID).
		Update("role_id", roleID), "update role")
}

func (s *Store) SoftDeleteMember(ctx context.Context, tenantID, userID string, at time.Time) error {
	return affected(s.users(ctx).Where("tenant_id = ? AND id = ?", tenantID, userID).
		Update("deleted_at", at), "remove user")
}

func (s *Store) HardDeleteUser(ctx context.Context, userID string) error {
	return affected(s.db.WithContext(ctx).Delete(&userModel{}, "id = ?", userID), "delete user")
}

// RecordLoginFailure counts in SQL so parallel attempts can't skip the lockout.
// The counter restarts once an earlier lock has expired.
func (s *Store) RecordLoginFailure(ctx context.Context, userID string, now time.Time, maxAttempts int, lockUntil time.Time) error {
	const next = `(CASE WHEN locked_until <= @now THEN 1 ELSE failed_login_count + 1 END)`
	err := s.db.WithContext(ctx).Exec(
		`UPDATE users SET failed_login_count = `+next+`,
		 locked_until = CASE WHEN `+next+` >= @max THEN @until::timestamptz ELSE NULL END
		 WHERE id = @id`,
		map[string]any{"now": now, "max": maxAttempts, "until": lockUntil, "id": userID},
	).Error
	return translate(err, "record login failure")
}

func (s *Store) ResetLoginFailures(ctx context.Context, userID string) error {
	err := s.db.WithContext(ctx).Exec(
		"UPDATE users SET failed_login_count = 0, locked_until = NULL WHERE id = ?", userID).Error
	return translate(err, "reset login failures")
}

// paginate orders newest first and continues after the cursor.
func paginate(query *gorm.DB, page domain.PageQuery) *gorm.DB {
	if page.After != nil {
		query = query.Where("(created_at, id) < (?, ?)", page.After.CreatedAt, page.After.ID)
	}
	return query.Order("created_at DESC, id DESC").Limit(page.Limit)
}
