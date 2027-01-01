// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// PubSub Service's integration tests, exactly like db/project/dbtest
// does for Project Service - a separate package because it migrates
// db/pubsub's schema.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/internal/dbtestutil"
	pubsub "github.com/lon9/minerva/db/pubsub"
)

// NewPostgres starts a disposable, migrated Postgres container and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
func NewPostgres(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "pubsub_test", pubsub.Migrate)
}
