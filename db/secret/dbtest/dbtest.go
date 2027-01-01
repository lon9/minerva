// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// Secret Service's integration tests, like db/ai/dbtest does for AI Service.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/internal/dbtestutil"
	secretdb "github.com/lon9/minerva/db/secret"
)

// NewPostgres starts a disposable, migrated Postgres container and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
func NewPostgres(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "secret_test", secretdb.Migrate)
}
