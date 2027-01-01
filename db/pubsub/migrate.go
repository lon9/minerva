// Package pubsub owns PubSub Service's own Postgres schema: the
// embedded migrations under migrations/ and the Migrate function that
// applies them. This is a separate database from IAM's/Project's
// (pubsub-service-design.md 3: PubSub Service has its own
// Postgres instance).
package pubsub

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
	return dbmigrate.Up("db/pubsub", dsn, migrationsFS)
}
