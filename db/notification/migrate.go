// Package notification owns Notification Service's Postgres schema: the
// embedded migrations under migrations/ and the Migrate function that applies
// them (notification-service-design.md 5章). A separate database from every
// other service's - notification_events/notification_recipients/
// notification_reads share IAM's/Project Service's project_id and principal_id
// values only as opaque strings.
package notification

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
	return dbmigrate.Up("db/notification", dsn, migrationsFS)
}
