package main

import (
	"context"
	"fmt"
	"os"

	manifestdb "github.com/lon9/minerva/db/manifest"
	"github.com/lon9/minerva/pkg/dbconfig"
)

// migrateCommand is the subcommand name: `manifest-admin migrate`.
const migrateCommand = "migrate"

// runMigrate applies the schema (ADR-0143). The serving process never migrates,
// so its database user needs no DDL privilege.
func runMigrate(ctx context.Context) error {
	databaseURL := os.Getenv("MANIFEST_ADMIN_DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("MANIFEST_ADMIN_DATABASE_URL is required")
	}
	if err := dbconfig.MigrateWithContext(ctx, databaseURL, manifestdb.Migrate); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}
