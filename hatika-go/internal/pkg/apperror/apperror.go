// Package apperror is the single place that maps error codes to HTTP statuses.
package apperror

import (
	"context"
	"errors"
	"net/http"

	"hatika-go/internal/domain"
)

type Code string

const (
	CodeInvalidRequest   Code = "invalid_request"
	CodeValidation       Code = "validation_failed"
	CodeUnauthorized     Code = "unauthorized"
	CodeForbidden        Code = "forbidden"
	CodeNotFound         Code = "not_found"
	CodeMethodNotAllowed Code = "method_not_allowed"
	CodeConflict         Code = "conflict"
	CodeTooLarge         Code = "payload_too_large"
	CodeUpgradeRequired  Code = "upgrade_required"
	CodeRateLimited      Code = "rate_limited"
	CodeUnavailable      Code = "unavailable"
	CodeInternal         Code = "internal_error"
)

var statuses = map[Code]int{
	CodeInvalidRequest:   http.StatusBadRequest,
	CodeValidation:       http.StatusUnprocessableEntity,
	CodeUnauthorized:     http.StatusUnauthorized,
	CodeForbidden:        http.StatusForbidden,
	CodeNotFound:         http.StatusNotFound,
	CodeMethodNotAllowed: http.StatusMethodNotAllowed,
	CodeConflict:         http.StatusConflict,
	CodeTooLarge:         http.StatusRequestEntityTooLarge,
	CodeUpgradeRequired:  http.StatusUpgradeRequired,
	CodeRateLimited:      http.StatusTooManyRequests,
	CodeUnavailable:      http.StatusServiceUnavailable,
	CodeInternal:         http.StatusInternalServerError,
}

// Error is safe to send to clients: Message and Fields never carry internals.
type Error struct {
	Code    Code
	Message string
	Fields  map[string]string
	cause   error
}

func (e *Error) Error() string {
	if e.cause != nil {
		return string(e.Code) + ": " + e.cause.Error()
	}
	return string(e.Code) + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.cause }

func (e *Error) Status() int { return statuses[e.Code] }

func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

func Validation(fields map[string]string) *Error {
	return &Error{Code: CodeValidation, Message: "validation failed", Fields: fields}
}

func NotFound() *Error { return New(CodeNotFound, "not found") }

func Unauthorized() *Error { return New(CodeUnauthorized, "authentication required") }

func Forbidden() *Error { return New(CodeForbidden, "you do not have permission to do this") }

// From converts any error to a client-safe one. Unknown errors become a
// generic 500 and keep the cause for the server log.
func From(err error) *Error {
	var appErr *Error
	switch {
	case errors.As(err, &appErr):
		return appErr
	case errors.Is(err, domain.ErrNotFound):
		return NotFound()
	case errors.Is(err, domain.ErrConflict):
		return &Error{Code: CodeConflict, Message: "already exists", cause: err}
	case errors.Is(err, context.DeadlineExceeded):
		return &Error{Code: CodeUnavailable, Message: "request timed out", cause: err}
	default:
		return &Error{Code: CodeInternal, Message: "internal server error", cause: err}
	}
}
