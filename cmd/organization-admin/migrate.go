package main

import (
	"context"
	"fmt"
	"os"

	organizationdb "github.com/lon9/minerva/db/organization"
	"github.com/lon9/minerva/pkg/dbconfig"
)

// migrateCommand is the subcommand name: `organization-admin migrate`.
const migrateCommand = "migrate"

// runMigrate is the entrypoint for `organization-admin migrate`, the schema-migration
// Job the Helm chart runs before the new replicas start (ADR-0143). The serving
// process never migrates, so its database user needs no DDL privilege. It needs
// only the database URL and stays away from the rest of the configuration.
//
// organizationdb.Migrate takes no context and can sit in golang-migrate's advisory-lock
// wait with no timeout, so a cancelled ctx (SIGTERM) abandons it.
func runMigrate(ctx context.Context) error {
	databaseURL := os.Getenv("ORGANIZATION_ADMIN_DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("ORGANIZATION_ADMIN_DATABASE_URL is required")
	}
	if err := dbconfig.MigrateWithContext(ctx, databaseURL, organizationdb.Migrate); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}
