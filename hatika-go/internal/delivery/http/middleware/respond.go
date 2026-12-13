// Package middleware holds the HTTP middleware and the single error writer.
package middleware

import (
	"github.com/gin-gonic/gin"

	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
)

const (
	requestIDKey = "request_id"
	principalKey = "principal"
)

type errorBody struct {
	Code      apperror.Code     `json:"code"`
	Message   string            `json:"message"`
	Fields    map[string]string `json:"fields,omitempty"`
	RequestID string            `json:"request_id"`
}

// Fail writes the one error shape of the API and stops the chain. The cause is
// kept on the context for the access log and never sent to the client.
func Fail(c *gin.Context, err error) {
	appErr := apperror.From(err)
	_ = c.Error(err)
	c.AbortWithStatusJSON(appErr.Status(), gin.H{"error": errorBody{
		Code: appErr.Code, Message: appErr.Message, Fields: appErr.Fields, RequestID: c.GetString(requestIDKey),
	}})
}

// Principal returns the authenticated caller, if any.
func Principal(c *gin.Context) (domain.Principal, bool) {
	v, ok := c.Get(principalKey)
	if !ok {
		return domain.Principal{}, false
	}
	p, ok := v.(domain.Principal)
	return p, ok
}

// Meta describes the request origin for the audit log.
func Meta(c *gin.Context) domain.RequestMeta {
	ua := []rune(c.Request.UserAgent())
	if len(ua) > 256 {
		ua = ua[:256]
	}
	return domain.RequestMeta{IP: c.ClientIP(), UserAgent: string(ua)}
}
