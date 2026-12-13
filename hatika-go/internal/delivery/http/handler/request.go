// Package handler translates HTTP requests to usecase calls. No business rules here.
package handler

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"hatika-go/internal/delivery/http/dto"
	"hatika-go/internal/delivery/http/middleware"
	"hatika-go/internal/domain"
	"hatika-go/internal/pkg/apperror"
)

const (
	defaultLimit = 20
	maxLimit     = 100
)

// bind decodes and validates a JSON body. It writes the error itself.
func bind(c *gin.Context, into any) bool {
	err := c.ShouldBindJSON(into)
	if err == nil {
		return true
	}
	var invalid validator.ValidationErrors
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		middleware.Fail(c, apperror.New(apperror.CodeTooLarge, "request body is too large"))
	case errors.As(err, &invalid):
		fields := map[string]string{}
		for _, f := range invalid {
			fields[f.Field()] = strings.TrimSpace("failed rule " + f.Tag() + " " + f.Param())
		}
		middleware.Fail(c, apperror.Validation(fields))
	default:
		middleware.Fail(c, apperror.New(apperror.CodeInvalidRequest, "request body is not valid JSON"))
	}
	return false
}

// principal is only called behind middleware.Authenticate.
func principal(c *gin.Context) domain.Principal {
	p, _ := middleware.Principal(c)
	return p
}

// pathID rejects malformed IDs with the same 404 as unknown ones.
func pathID(c *gin.Context) (string, bool) {
	id := c.Param("id")
	if len(id) != 36 || uuid.Validate(id) != nil {
		middleware.Fail(c, apperror.NotFound())
		return "", false
	}
	return id, true
}

// pageQuery reads ?limit and ?cursor. One extra row is requested to learn
// whether there is a next page.
func pageQuery(c *gin.Context) (domain.PageQuery, int, bool) {
	limit := defaultLimit
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxLimit {
			middleware.Fail(c, apperror.Validation(map[string]string{"limit": "must be between 1 and 100"}))
			return domain.PageQuery{}, 0, false
		}
		limit = n
	}
	q := domain.PageQuery{Limit: limit + 1}
	if raw := c.Query("cursor"); raw != "" {
		cursor, ok := decodeCursor(raw)
		if !ok {
			middleware.Fail(c, apperror.Validation(map[string]string{"cursor": "is not valid"}))
			return domain.PageQuery{}, 0, false
		}
		q.After = &cursor
	}
	return q, limit, true
}

func page[A, B any](items []A, limit int, convert func(A) B, cursor func(A) domain.Cursor) dto.Page[B] {
	next := ""
	if len(items) > limit {
		items = items[:limit]
		last := cursor(items[limit-1])
		next = base64.RawURLEncoding.EncodeToString([]byte(last.CreatedAt.Format(time.RFC3339Nano) + "|" + last.ID))
	}
	return dto.Page[B]{Items: dto.Map(items, convert), NextCursor: next}
}

func decodeCursor(raw string) (domain.Cursor, bool) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return domain.Cursor{}, false
	}
	at, id, ok := strings.Cut(string(b), "|")
	if !ok || uuid.Validate(id) != nil {
		return domain.Cursor{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return domain.Cursor{}, false
	}
	return domain.Cursor{CreatedAt: t, ID: id}, true
}
