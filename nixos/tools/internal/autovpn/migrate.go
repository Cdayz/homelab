package autovpn

import (
	"embed"
	"errors"
	"fmt"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

//go:embed migrations/*.sql
var migrations embed.FS

func newMigrator(path string) (*migrate.Migrate, error) {
	source, err := iofs.New(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	conn, err := openDatabase(path, false)
	if err != nil {
		return nil, errors.Join(err, source.Close())
	}
	driver, err := sqlite3.WithInstance(conn, &sqlite3.Config{DatabaseName: path})
	if err != nil {
		return nil, errors.Join(err, source.Close(), conn.Close())
	}
	m, err := migrate.NewWithInstance("iofs", source, "sqlite3", driver)
	if err != nil {
		return nil, errors.Join(err, source.Close(), driver.Close())
	}
	return m, nil
}

func migrateDatabase(path string) error {
	m, err := newMigrator(path)
	if err != nil {
		return fmt.Errorf("open migrations: %w", err)
	}
	err = m.Up()
	if errors.Is(err, migrate.ErrNoChange) {
		err = nil
	}
	sourceErr, dbErr := m.Close()
	return errors.Join(err, sourceErr, dbErr)
}
