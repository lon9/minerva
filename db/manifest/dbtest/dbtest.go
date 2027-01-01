// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// the manifest service's integration tests.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/internal/dbtestutil"
	manifestdb "github.com/lon9/minerva/db/manifest"
)

// NewPostgres starts a disposable, migrated Postgres and returns a pool to it.
func NewPostgres(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "manifest_test", manifestdb.Migrate)
}
