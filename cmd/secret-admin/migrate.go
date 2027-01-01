package main

import (
	"context"
	"fmt"
	"os"

	secretdb "github.com/lon9/minerva/db/secret"
	"github.com/lon9/minerva/pkg/dbconfig"
)

// migrateCommand is the subcommand name: `secret-admin migrate`.
const migrateCommand = "migrate"

// runMigrate applies the schema (ADR-0143). The serving process never migrates,
// so its database user needs no DDL privilege.
func runMigrate(ctx context.Context) error {
	databaseURL := os.Getenv("SECRET_ADMIN_DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("SECRET_ADMIN_DATABASE_URL is required")
	}
	if err := dbconfig.MigrateWithContext(ctx, databaseURL, secretdb.Migrate); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}
