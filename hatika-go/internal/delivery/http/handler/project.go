package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"hatika-go/internal/delivery/http/dto"
	"hatika-go/internal/delivery/http/middleware"
	"hatika-go/internal/domain"
	"hatika-go/internal/usecase/project"
)

type Project struct {
	service *project.Service
}

func NewProject(service *project.Service) *Project { return &Project{service: service} }

func (h *Project) List(c *gin.Context) {
	q, limit, ok := pageQuery(c)
	if !ok {
		return
	}
	filter := domain.ProjectFilter{Name: c.Query("name"), Code: c.Query("code")}
	projects, err := h.service.List(c.Request.Context(), principal(c), filter, q)
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, page(projects, limit, dto.FromProject, func(p domain.Project) domain.Cursor {
		return domain.Cursor{CreatedAt: p.CreatedAt, ID: p.ID}
	}))
}

func (h *Project) Get(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	p, err := h.service.Get(c.Request.Context(), principal(c), id)
	h.respond(c, http.StatusOK, p, err)
}

func (h *Project) Create(c *gin.Context) {
	var req dto.ProjectRequest
	if !bind(c, &req) {
		return
	}
	p, err := h.service.Create(c.Request.Context(), principal(c), input(req))
	h.respond(c, http.StatusCreated, p, err)
}

func (h *Project) Update(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req dto.ProjectRequest
	if !bind(c, &req) {
		return
	}
	p, err := h.service.Update(c.Request.Context(), principal(c), id, input(req))
	h.respond(c, http.StatusOK, p, err)
}

func (h *Project) Delete(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.service.Delete(c.Request.Context(), principal(c), id); err != nil {
		middleware.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Project) respond(c *gin.Context, status int, p domain.Project, err error) {
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.JSON(status, dto.FromProject(p))
}

func input(r dto.ProjectRequest) project.Input {
	return project.Input{Name: r.Name, Code: r.Code, Description: r.Description}
}
