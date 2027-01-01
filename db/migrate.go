// Package db owns IAM's Postgres schema: the embedded migrations under
// migrations/ and the Migrate function that applies them.
package db

import (
	"embed"

	"github.com/lon9/minerva/pkg/dbmigrate"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Migrate applies every pending up migration in migrations/ against the
// Postgres database at dsn (a standard "postgres://" or "postgresql://" URL,
// e.g. as used by pgxpool). It is idempotent: running it again against an
// already-migrated database is a no-op.
func Migrate(dsn string) error {
	return dbmigrate.Up("db", dsn, migrationsFS)
}

// MigrateTo moves the database at dsn to exactly the given migration version,
// applying up migrations or reverting down ones as needed. It exists so that
// tests can seed data in an older schema and then exercise a single
// migration's data transformation (e.g. a backfill) in both directions; the
// services themselves only ever call Migrate.
func MigrateTo(dsn string, version uint) error {
	m, err := dbmigrate.New("db", dsn, migrationsFS)
	if err != nil {
		return err
	}
	defer m.Close()
	return m.To(version)
}
