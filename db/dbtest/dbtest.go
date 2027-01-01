// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// integration tests (constraint tests, repository tests) via testcontainers.
// It is a test-only helper, not shipped in any service binary.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db"
	"github.com/lon9/minerva/db/internal/dbtestutil"
)

// NewPostgres starts a disposable, migrated Postgres container and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
func NewPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "iam_test", db.Migrate)
}
