package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"hatika-go/internal/delivery/http/dto"
	"hatika-go/internal/delivery/http/middleware"
	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
	"hatika-go/internal/usecase/auth"
)

const (
	refreshCookie = "refresh_token"
	// The cookie is only ever sent to the web auth endpoints.
	cookiePath = "/api/v1/web/auth"
)

// Auth serves one client type. Web and mobile differ only in how the refresh
// token travels; the rules are in usecase/auth.
type Auth struct {
	service *auth.Service
	client  domain.ClientType
}

func NewAuth(service *auth.Service, client domain.ClientType) *Auth {
	return &Auth{service: service, client: client}
}

func (h *Auth) info(c *gin.Context, model, os string) auth.ClientInfo {
	return auth.ClientInfo{RequestMeta: middleware.Meta(c), Client: h.client, DeviceModel: model, DeviceOS: os}
}

func (h *Auth) Register(c *gin.Context) {
	var req dto.RegisterRequest
	if !bind(c, &req) {
		return
	}
	s, err := h.service.Register(c.Request.Context(), auth.RegisterInput{
		TenantName: req.TenantName, Name: req.Name, Email: req.Email, Password: req.Password,
	}, h.info(c, req.DeviceModel, req.DeviceOS))
	h.respond(c, http.StatusCreated, s, err)
}

func (h *Auth) Login(c *gin.Context) {
	var req dto.LoginRequest
	if !bind(c, &req) {
		return
	}
	s, err := h.service.Login(c.Request.Context(), req.Email, req.Password, h.info(c, req.DeviceModel, req.DeviceOS))
	h.respond(c, http.StatusOK, s, err)
}

func (h *Auth) Refresh(c *gin.Context) {
	var token, model, os string
	if h.client == domain.ClientWeb {
		cookie, err := c.Cookie(refreshCookie)
		if err != nil || cookie == "" {
			middleware.Fail(c, apperror.Unauthorized())
			return
		}
		token = cookie
	} else {
		var req dto.RefreshRequest
		if !bind(c, &req) {
			return
		}
		token, model, os = req.RefreshToken, req.DeviceModel, req.DeviceOS
	}
	s, err := h.service.Refresh(c.Request.Context(), token, h.info(c, model, os))
	var appErr *apperror.Error
	if h.client == domain.ClientWeb && errors.As(err, &appErr) && appErr.Code == apperror.CodeUnauthorized {
		clearCookie(c)
	}
	h.respond(c, http.StatusOK, s, err)
}

func (h *Auth) Logout(c *gin.Context) {
	var token string
	if h.client == domain.ClientWeb {
		token, _ = c.Cookie(refreshCookie)
		clearCookie(c)
	} else {
		var req dto.RefreshRequest
		if !bind(c, &req) {
			return
		}
		token = req.RefreshToken
	}
	if token != "" {
		if err := h.service.Logout(c.Request.Context(), token, h.client); err != nil {
			middleware.Fail(c, err)
			return
		}
	}
	c.Status(http.StatusNoContent)
}

// LogoutAll works for both client types; it needs an access token.
func LogoutAll(service *auth.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := service.LogoutAll(c.Request.Context(), principal(c), middleware.Meta(c)); err != nil {
			middleware.Fail(c, err)
			return
		}
		clearCookie(c)
		c.Status(http.StatusNoContent)
	}
}

func (h *Auth) respond(c *gin.Context, status int, s auth.Session, err error) {
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	body := dto.Session{
		AccessToken: s.AccessToken, TokenType: "Bearer",
		ExpiresIn: int(s.AccessTTL.Seconds()), User: dto.FromUser(s.User),
	}
	if h.client == domain.ClientWeb {
		setCookie(c, s.RefreshToken, int(s.RefreshTTL.Seconds()))
	} else {
		body.RefreshToken, body.RefreshExpiresIn = s.RefreshToken, int(s.RefreshTTL.Seconds())
	}
	c.JSON(status, body)
}

func setCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: refreshCookie, Value: value, Path: cookiePath, MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

func clearCookie(c *gin.Context) { setCookie(c, "", -1) }
