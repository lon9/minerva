// Package secret owns Secret Service's own Postgres schema: the embedded
// migrations under migrations/ and the Migrate function that applies them
// (secret-service-design.md 2: Secret Service has its own database).
package secret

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
	return dbmigrate.Up("db/secret", dsn, migrationsFS)
}
