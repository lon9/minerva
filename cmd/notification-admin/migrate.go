package main

import (
	"context"
	"fmt"
	"os"

	notificationdb "github.com/lon9/minerva/db/notification"
	"github.com/lon9/minerva/pkg/dbconfig"
)

// migrateCommand is the subcommand name: `notification-admin migrate`.
const migrateCommand = "migrate"

// runMigrate is the entrypoint for `notification-admin migrate`, the
// schema-migration Job the Helm chart runs before the new replicas start. The
// serving process never migrates, so its database user needs no DDL privilege.
// It needs only the database URL and stays away from the rest of the
// configuration.
//
// notificationdb.Migrate takes no context and can sit in golang-migrate's
// advisory-lock wait with no timeout, so a cancelled ctx (SIGTERM) abandons it:
// the caller returns and the process exits.
func runMigrate(ctx context.Context) error {
	databaseURL := os.Getenv("NOTIFICATION_ADMIN_DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("NOTIFICATION_ADMIN_DATABASE_URL is required")
	}
	if err := dbconfig.MigrateWithContext(ctx, databaseURL, notificationdb.Migrate); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}
