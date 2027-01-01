// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// AI Service's integration tests, exactly like db/pubsub/dbtest does for
// PubSub Service - a separate package because it migrates db/ai's schema.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	ai "github.com/lon9/minerva/db/ai"
	"github.com/lon9/minerva/db/internal/dbtestutil"
)

// NewPostgres starts a disposable, migrated Postgres container and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
func NewPostgres(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "ai_test", ai.Migrate)
}
