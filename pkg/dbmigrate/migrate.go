// Package dbmigrate applies a service's embedded golang-migrate migrations to
// its Postgres database. Every db/<service>.Migrate is a one-line call into
// Up, so the DSN handling and the password scrubbing live in one place.
package dbmigrate

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/lon9/minerva/pkg/dbconfig"
)

// Migrator is a golang-migrate instance whose errors are scrubbed of the DSN's
// password.
type Migrator struct {
	m    *migrate.Migrate
	name string
	dsn  string
}

// New opens a migrator for the migrations under "migrations" in fsys against
// the Postgres database at dsn (a "postgres://" or "postgresql://" URL). name
// prefixes every error (e.g. "db/notification").
//
// The DSN carries the password and callers log the returned error, so no error
// may include it: the DSN errors are fixed messages (the underlying parse
// errors echo the whole URL, and a keyword-form DSN has no URL to scrub) and
// the rest are scrubbed.
func New(name, dsn string, fsys fs.FS) (*Migrator, error) {
	source, err := iofs.New(fsys, "migrations")
	if err != nil {
		return nil, fmt.Errorf("%s: load embedded migrations: %w", name, err)
	}

	// golang-migrate's pgx/v5 database driver is registered under the "pgx5"
	// scheme rather than "postgres"/"postgresql".
	schemeSep := strings.Index(dsn, "://")
	if schemeSep < 0 {
		return nil, fmt.Errorf("%s: dsn has no scheme", name)
	}
	migrateDSN := "pgx5" + dsn[schemeSep:]
	if _, err := url.Parse(migrateDSN); err != nil {
		return nil, fmt.Errorf("%s: dsn is not a valid URL", name)
	}

	m, err := migrate.NewWithSourceInstance("iofs", source, migrateDSN)
	if err != nil {
		return nil, dbconfig.RedactPassword(fmt.Errorf("%s: init migrator: %w", name, err), migrateDSN)
	}
	return &Migrator{m: m, name: name, dsn: migrateDSN}, nil
}

// Close releases the migrator's source and database connections.
func (g *Migrator) Close() { _, _ = g.m.Close() }

// Up applies every pending up migration. It is idempotent: running it against
// an already-migrated database is a no-op.
func (g *Migrator) Up() error {
	if err := g.m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return dbconfig.RedactPassword(fmt.Errorf("%s: apply migrations: %w", g.name, err), g.dsn)
	}
	return nil
}

// To moves the database to exactly version, applying up migrations or
// reverting down ones as needed.
func (g *Migrator) To(version uint) error {
	if err := g.m.Migrate(version); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return dbconfig.RedactPassword(fmt.Errorf("%s: migrate to version %d: %w", g.name, version, err), g.dsn)
	}
	return nil
}

// Up applies every pending up migration under "migrations" in fsys to the
// database at dsn.
func Up(name, dsn string, fsys fs.FS) error {
	g, err := New(name, dsn, fsys)
	if err != nil {
		return err
	}
	defer g.Close()
	return g.Up()
}
