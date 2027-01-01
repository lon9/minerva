// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// Project Service's integration tests, exactly like db/dbtest does for IAM -
// a separate package because it migrates db/project's schema, not IAM's.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/internal/dbtestutil"
	project "github.com/lon9/minerva/db/project"
)

// NewPostgres starts a disposable, migrated Postgres container and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
func NewPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "project_test", project.Migrate)
}
