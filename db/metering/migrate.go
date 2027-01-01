// Package metering owns Metering Service's own Postgres schema: the embedded
// migrations under migrations/ and the Migrate function that applies them.
// It is a separate database from every other service's (metering-service-design.md 2.)
package metering

import (
	"embed"

	"github.com/lon9/minerva/pkg/dbmigrate"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Migrate applies every pending up migration in migrations/ against the
// Postgres database at dsn. It is idempotent: running it again against an
// already-migrated database is a no-op.
func Migrate(dsn string) error {
	return dbmigrate.Up("db/metering", dsn, migrationsFS)
}
