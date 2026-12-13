// Package logger builds the JSON logger.
package logger

import (
	"io"
	"log/slog"
)

// New returns a JSON logger. Never log tokens, passwords, bodies or full emails.
func New(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, nil))
}
