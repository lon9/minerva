// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// Metering Service's integration tests, like db/routing/dbtest does for
// Routing Service - a separate package because it migrates db/metering's schema.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/internal/dbtestutil"
	metering "github.com/lon9/minerva/db/metering"
)

// NewPostgres starts a disposable, migrated Postgres container and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
func NewPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "metering_test", metering.Migrate)
}
