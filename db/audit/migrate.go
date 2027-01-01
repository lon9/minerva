// Package audit owns Audit Log Service's own Postgres schema: the embedded
// migrations under migrations/ and the Migrate function that applies them.
// This is a separate database from IAM's (db.Migrate) and Project's
// (db/project.Migrate) - audit-log-design.md 4章: events themselves live in
// ClickHouse (db/auditch); Postgres holds only the small, transactional
// metadata (retention policies, archive runs, and the ClickHouse migration
// state and lock), sharing IAM's project_id values only as opaque strings.
package audit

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
	return dbmigrate.Up("db/audit", dsn, migrationsFS)
}
