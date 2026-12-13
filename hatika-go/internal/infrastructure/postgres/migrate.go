package postgres

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/golang-migrate/migrate/v4"
	pgxmigrate "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver

	"hatika-go/migrations"
)

// Migrate runs "up", "down" (one step) or "status" with the embedded SQL files.
func Migrate(url, command string) (status string, err error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return "", fmt.Errorf("open database: %w", err)
	}
	driver, err := pgxmigrate.WithInstance(db, &pgxmigrate.Config{})
	if err != nil {
		return "", errors.Join(fmt.Errorf("prepare migration driver: %w", err), db.Close())
	}
	source, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return "", errors.Join(fmt.Errorf("read migrations: %w", err), db.Close())
	}
	m, err := migrate.NewWithInstance("iofs", source, "pgx5", driver)
	if err != nil {
		return "", errors.Join(fmt.Errorf("create migrator: %w", err), db.Close())
	}
	defer func() {
		sourceErr, dbErr := m.Close()
		err = errors.Join(err, sourceErr, dbErr)
	}()

	switch command {
	case "up":
		err = m.Up()
	case "down":
		err = m.Steps(-1)
	case "status":
	default:
		return "", fmt.Errorf("unknown command %q: use up, down or status", command)
	}
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return "", fmt.Errorf("migrate %s: %w", command, err)
	}

	version, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return "no migrations applied", nil
	}
	if err != nil {
		return "", fmt.Errorf("read version: %w", err)
	}
	return fmt.Sprintf("version %d (dirty: %t)", version, dirty), nil
}
