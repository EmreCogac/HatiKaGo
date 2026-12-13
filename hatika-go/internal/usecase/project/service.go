// Package project is the example resource. Copy it to add your own.
package project

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
)

type Input struct {
	Name        string
	Code        string
	Description string
}

type Service struct {
	store domain.ProjectStore
	clock domain.Clock
}

func New(store domain.ProjectStore, clock domain.Clock) *Service {
	return &Service{store: store, clock: clock}
}

// Every call is scoped to the caller's tenant: another tenant's project is
// indistinguishable from one that does not exist.

func (s *Service) List(ctx context.Context, p domain.Principal, f domain.ProjectFilter, page domain.PageQuery) ([]domain.Project, error) {
	return s.store.ListProjects(ctx, p.TenantID, f, page)
}

func (s *Service) Get(ctx context.Context, p domain.Principal, id string) (domain.Project, error) {
	return s.store.GetProject(ctx, p.TenantID, id)
}

func (s *Service) Create(ctx context.Context, p domain.Principal, in Input) (domain.Project, error) {
	in, err := clean(in)
	if err != nil {
		return domain.Project{}, err
	}
	now := s.clock.Now()
	project := domain.Project{
		ID: uuid.NewString(), TenantID: p.TenantID,
		Name: in.Name, Code: in.Code, Description: in.Description,
		CreatedBy: &p.UserID, UpdatedBy: &p.UserID, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.CreateProject(ctx, &project); err != nil {
		return domain.Project{}, codeTaken(err)
	}
	return project, nil
}

func (s *Service) Update(ctx context.Context, p domain.Principal, id string, in Input) (domain.Project, error) {
	in, err := clean(in)
	if err != nil {
		return domain.Project{}, err
	}
	project, err := s.store.GetProject(ctx, p.TenantID, id)
	if err != nil {
		return domain.Project{}, err
	}
	project.Name, project.Code, project.Description = in.Name, in.Code, in.Description
	project.UpdatedBy, project.UpdatedAt = &p.UserID, s.clock.Now()
	if err := s.store.UpdateProject(ctx, &project); err != nil {
		return domain.Project{}, codeTaken(err)
	}
	return project, nil
}

func (s *Service) Delete(ctx context.Context, p domain.Principal, id string) error {
	return s.store.SoftDeleteProject(ctx, p.TenantID, id, p.UserID, s.clock.Now())
}

func clean(in Input) (Input, error) {
	in.Name, in.Code = strings.TrimSpace(in.Name), strings.TrimSpace(in.Code)
	if in.Name == "" || in.Code == "" {
		return in, apperror.Validation(map[string]string{"name": "name and code must not be blank"})
	}
	return in, nil
}

func codeTaken(err error) error {
	if errors.Is(err, domain.ErrConflict) {
		return apperror.New(apperror.CodeConflict, "project code is already in use")
	}
	return err
}
