package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"hatika-go/internal/delivery/http/dto"
	"hatika-go/internal/delivery/http/middleware"
	"hatika-go/internal/domain"
	"hatika-go/internal/usecase/user"
)

type User struct {
	service *user.Service
}

func NewUser(service *user.Service) *User { return &User{service: service} }

func (h *User) Me(c *gin.Context) {
	profile, err := h.service.Me(c.Request.Context(), principal(c))
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.FromProfile(profile))
}

func (h *User) Export(c *gin.Context) {
	export, err := h.service.Export(c.Request.Context(), principal(c), middleware.Meta(c))
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.FromExport(export))
}

func (h *User) DeleteMe(c *gin.Context) {
	if err := h.service.DeleteAccount(c.Request.Context(), principal(c), middleware.Meta(c)); err != nil {
		middleware.Fail(c, err)
		return
	}
	clearCookie(c)
	c.Status(http.StatusNoContent)
}

func (h *User) RegisterDevice(c *gin.Context) {
	var req dto.DeviceRequest
	if !bind(c, &req) {
		return
	}
	err := h.service.RegisterDevice(c.Request.Context(), principal(c), domain.Device{
		DeviceID: req.DeviceID, Platform: req.Platform, PushToken: req.PushToken,
	})
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *User) ListRoles(c *gin.Context) {
	roles, err := h.service.ListRoles(c.Request.Context(), principal(c))
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": dto.Map(roles, func(r domain.Role) dto.Role {
		return dto.Role{Name: r.Name, Permissions: r.Permissions}
	})})
}

func (h *User) List(c *gin.Context) {
	q, limit, ok := pageQuery(c)
	if !ok {
		return
	}
	users, err := h.service.ListMembers(c.Request.Context(), principal(c), q)
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, page(users, limit, dto.FromUser, func(u domain.User) domain.Cursor {
		return domain.Cursor{CreatedAt: u.CreatedAt, ID: u.ID}
	}))
}

func (h *User) Create(c *gin.Context) {
	var req dto.CreateUserRequest
	if !bind(c, &req) {
		return
	}
	u, err := h.service.CreateMember(c.Request.Context(), principal(c), user.CreateMemberInput{
		Email: req.Email, Name: req.Name, Password: req.Password, Role: req.Role,
	}, middleware.Meta(c))
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, dto.FromUser(u))
}

func (h *User) ChangeRole(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req dto.ChangeRoleRequest
	if !bind(c, &req) {
		return
	}
	u, err := h.service.ChangeRole(c.Request.Context(), principal(c), id, req.Role, middleware.Meta(c))
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.FromUser(u))
}

func (h *User) Remove(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.service.RemoveMember(c.Request.Context(), principal(c), id, middleware.Meta(c)); err != nil {
		middleware.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
