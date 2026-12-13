// Package postgres implements domain.Store. GORM models live only here.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"hatika-go/internal/domain"
)

// Open connects to the database. The schema is managed by migrations, never AutoMigrate.
func Open(ctx context.Context, url string, clock domain.Clock) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(url), &gorm.Config{
		// GORM's logger would print query values; errors are logged by the HTTP layer.
		Logger:         logger.Discard,
		NowFunc:        clock.Now,
		TranslateError: true,
	})
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get connection pool: %w", err)
	}
	sqlDB.SetMaxOpenConns(25)
	sqlDB.SetMaxIdleConns(5)
	sqlDB.SetConnMaxLifetime(time.Hour)
	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return db, nil
}

// RejectSuperuser fails when the application connects with a superuser role.
func RejectSuperuser(ctx context.Context, db *gorm.DB) error {
	var super bool
	err := db.WithContext(ctx).Raw("SELECT rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&super).Error
	if err != nil {
		return fmt.Errorf("check database role: %w", err)
	}
	if super {
		return errors.New("the application must not connect as a database superuser")
	}
	return nil
}

type Store struct {
	db *gorm.DB
}

var _ domain.Store = (*Store)(nil)

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) InTx(ctx context.Context, fn func(domain.Store) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&Store{db: tx})
	})
}

// translate maps GORM errors to domain errors.
func translate(err error, op string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return domain.ErrNotFound
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return fmt.Errorf("%s: %w", op, domain.ErrConflict)
	default:
		return fmt.Errorf("%s: %w", op, err)
	}
}

// affected turns an update that matched nothing into ErrNotFound.
func affected(res *gorm.DB, op string) error {
	if res.Error != nil {
		return translate(res.Error, op)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}
