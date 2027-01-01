// Package manifest owns the manifest service's own Postgres schema: the
// embedded migrations under migrations/ and the Migrate function that applies
// them (manifest-service-design.md: the service has its own database).
package manifest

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
	return dbmigrate.Up("db/manifest", dsn, migrationsFS)
}
