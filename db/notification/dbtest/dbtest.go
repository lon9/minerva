// Package dbtest spins up an ephemeral, fully-migrated Postgres instance for
// Notification Service's integration tests, exactly like db/audit/dbtest does
// for Audit Log Service - a separate package because it migrates
// db/notification's schema, not any other service's.
package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/internal/dbtestutil"
	notification "github.com/lon9/minerva/db/notification"
)

// NewPostgres starts a disposable, migrated Postgres container and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
func NewPostgres(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return dbtestutil.NewPostgres(t, "notification_test", notification.Migrate)
}
