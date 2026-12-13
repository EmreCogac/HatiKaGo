package postgres

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"hatika-go/internal/domain"
)

func (s *Store) CreateRefreshToken(ctx context.Context, t *domain.RefreshToken) error {
	m := refreshTokenModel{
		ID: t.ID, UserID: t.UserID, FamilyID: t.FamilyID, TokenHash: t.Hash, Client: string(t.Client),
		DeviceModel: t.DeviceModel, DeviceOS: t.DeviceOS, ExpiresAt: t.ExpiresAt, CreatedAt: t.CreatedAt,
	}
	return translate(s.db.WithContext(ctx).Create(&m).Error, "create refresh token")
}

func (s *Store) ConsumeRefreshToken(ctx context.Context, hash []byte, client domain.ClientType, now time.Time) (domain.RefreshToken, error) {
	var m refreshTokenModel
	// "revoked_at IS NULL" makes concurrent refreshes safe: only one gets the row.
	res := s.db.WithContext(ctx).Model(&m).Clauses(clause.Returning{}).
		Where("token_hash = ? AND client = ? AND revoked_at IS NULL AND expires_at > ?", hash, string(client), now).
		Update("revoked_at", now)
	if err := affected(res, "consume refresh token"); err != nil {
		return domain.RefreshToken{}, err
	}
	return m.toDomain(), nil
}

func (s *Store) FindRefreshToken(ctx context.Context, hash []byte) (domain.RefreshToken, error) {
	var m refreshTokenModel
	if err := s.db.WithContext(ctx).Take(&m, "token_hash = ?", hash).Error; err != nil {
		return domain.RefreshToken{}, translate(err, "find refresh token")
	}
	return m.toDomain(), nil
}

func (s *Store) RevokeFamily(ctx context.Context, familyID string, now time.Time) error {
	err := s.db.WithContext(ctx).Model(&refreshTokenModel{}).
		Where("family_id = ? AND revoked_at IS NULL", familyID).Update("revoked_at", now).Error
	return translate(err, "revoke token family")
}

func (s *Store) RevokeAllForUser(ctx context.Context, userID string, now time.Time) error {
	err := s.db.WithContext(ctx).Model(&refreshTokenModel{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).Update("revoked_at", now).Error
	return translate(err, "revoke user tokens")
}

func (s *Store) DeleteExpiredTokens(ctx context.Context, before time.Time) error {
	err := s.db.WithContext(ctx).Delete(&refreshTokenModel{}, "expires_at < ?", before).Error
	return translate(err, "delete expired tokens")
}

// projects scopes every project query to one tenant and hides soft-deleted rows.
func (s *Store) projects(ctx context.Context, tenantID string) *gorm.DB {
	return s.db.WithContext(ctx).Model(&projectModel{}).Where("tenant_id = ? AND deleted_at IS NULL", tenantID)
}

func (s *Store) CreateProject(ctx context.Context, p *domain.Project) error {
	m := projectModel{
		ID: p.ID, TenantID: p.TenantID, Name: p.Name, Code: p.Code, Description: p.Description,
		CreatedBy: p.CreatedBy, UpdatedBy: p.UpdatedBy, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	return translate(s.db.WithContext(ctx).Create(&m).Error, "create project")
}

func (s *Store) GetProject(ctx context.Context, tenantID, projectID string) (domain.Project, error) {
	var m projectModel
	if err := s.projects(ctx, tenantID).Where("id = ?", projectID).Take(&m).Error; err != nil {
		return domain.Project{}, translate(err, "get project")
	}
	return m.toDomain(), nil
}

func (s *Store) findProjects(query *gorm.DB) ([]domain.Project, error) {
	var models []projectModel
	if err := query.Find(&models).Error; err != nil {
		return nil, translate(err, "list projects")
	}
	out := make([]domain.Project, len(models))
	for i, m := range models {
		out[i] = m.toDomain()
	}
	return out, nil
}

func (s *Store) ListProjects(ctx context.Context, tenantID string, f domain.ProjectFilter, page domain.PageQuery) ([]domain.Project, error) {
	query := s.projects(ctx, tenantID)
	if f.Name != "" {
		query = query.Where("name ILIKE ?", contains(f.Name))
	}
	if f.Code != "" {
		query = query.Where("code ILIKE ?", contains(f.Code))
	}
	return s.findProjects(paginate(query, page))
}

func (s *Store) ListProjectsCreatedBy(ctx context.Context, tenantID, userID string) ([]domain.Project, error) {
	return s.findProjects(s.projects(ctx, tenantID).Where("created_by = ?", userID).Order("created_at"))
}

func (s *Store) UpdateProject(ctx context.Context, p *domain.Project) error {
	return affected(s.projects(ctx, p.TenantID).Where("id = ?", p.ID).Updates(map[string]any{
		"name": p.Name, "code": p.Code, "description": p.Description,
		"updated_by": p.UpdatedBy, "updated_at": p.UpdatedAt,
	}), "update project")
}

func (s *Store) SoftDeleteProject(ctx context.Context, tenantID, projectID, actorID string, at time.Time) error {
	return affected(s.projects(ctx, tenantID).Where("id = ?", projectID).
		Updates(map[string]any{"deleted_at": at, "deleted_by": actorID}), "delete project")
}

// contains builds a substring pattern, treating user input literally.
func contains(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s) + "%"
}

func (s *Store) UpsertDevice(ctx context.Context, d *domain.Device) error {
	db := s.db.WithContext(ctx)
	var token *string
	if d.PushToken != "" {
		token = &d.PushToken
		// A push token belongs to one device: move it away from any other account.
		err := db.Model(&deviceModel{}).Where("push_token = ? AND NOT (user_id = ? AND device_id = ?)",
			d.PushToken, d.UserID, d.DeviceID).Update("push_token", nil).Error
		if err != nil {
			return translate(err, "move push token")
		}
	}
	m := deviceModel{UserID: d.UserID, DeviceID: d.DeviceID, Platform: d.Platform, PushToken: token, LastSeenAt: d.LastSeenAt}
	err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "device_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"platform", "push_token", "last_seen_at"}),
	}).Create(&m).Error
	return translate(err, "save device")
}

func (s *Store) ListDevices(ctx context.Context, userID string) ([]domain.Device, error) {
	var models []deviceModel
	if err := s.db.WithContext(ctx).Where("user_id = ?", userID).Order("device_id").Find(&models).Error; err != nil {
		return nil, translate(err, "list devices")
	}
	out := make([]domain.Device, len(models))
	for i, m := range models {
		out[i] = domain.Device{UserID: m.UserID, DeviceID: m.DeviceID, Platform: m.Platform, LastSeenAt: m.LastSeenAt.UTC()}
	}
	return out, nil
}

func (s *Store) AddAuditEvent(ctx context.Context, e domain.AuditEvent) error {
	meta := e.Meta
	if meta == nil {
		meta = map[string]string{}
	}
	m := auditModel{
		TenantID: e.TenantID, UserID: e.UserID, Event: e.Event, IP: e.IP,
		UserAgent: e.UserAgent, Meta: meta, CreatedAt: e.CreatedAt,
	}
	return translate(s.db.WithContext(ctx).Create(&m).Error, "write audit log")
}

func (s *Store) ListAuditEvents(ctx context.Context, userID string) ([]domain.AuditEvent, error) {
	var models []auditModel
	if err := s.db.WithContext(ctx).Where("user_id = ?", userID).Order("id").Find(&models).Error; err != nil {
		return nil, translate(err, "read audit log")
	}
	out := make([]domain.AuditEvent, len(models))
	for i, m := range models {
		out[i] = domain.AuditEvent{Event: m.Event, IP: m.IP, UserAgent: m.UserAgent, CreatedAt: m.CreatedAt.UTC()}
	}
	return out, nil
}
