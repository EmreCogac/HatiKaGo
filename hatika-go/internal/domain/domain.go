// Package domain holds the entities and the ports of the application.
// It must not import gin, gorm or viper.
package domain

import (
	"errors"
	"strings"
	"time"
)

// Clock supplies the current time. Only infrastructure/clock may call time.Now.
type Clock interface {
	Now() time.Time
}

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
)

// NormalizeEmail is applied before an email is stored or looked up.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
