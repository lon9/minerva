// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// Audit Log Service's metadata integration tests, exactly like
// db/project/dbtest does for Project Service - a separate package because it
// migrates db/audit's schema, not IAM's or Project's.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	audit "github.com/lon9/minerva/db/audit"
	"github.com/lon9/minerva/db/internal/dbtestutil"
)

// NewPostgres starts a disposable, migrated Postgres container and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
func NewPostgres(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "audit_test", audit.Migrate)
}
