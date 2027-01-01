package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/dbtest"
)

func TestRunMigrateRequiresTheDatabaseURL(t *testing.T) {
	// Arrange
	t.Setenv("IAM_ADMIN_DATABASE_URL", "")

	// Act
	err := runMigrate(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "IAM_ADMIN_DATABASE_URL") {
		t.Fatalf("err = %v, want one naming IAM_ADMIN_DATABASE_URL", err)
	}
}

func TestRunMigrateReturnsWithoutMigratingWhenTheContextIsAlreadyCancelled(t *testing.T) {
	// Arrange
	t.Setenv("IAM_ADMIN_DATABASE_URL", "postgres://u:p@127.0.0.1:1/iam?sslmode=disable")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	err := runMigrate(ctx)

	// Assert
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestRunMigrateBuildsTheSchemaInAnEmptyDatabaseAndIsRepeatable(t *testing.T) {
	// Arrange
	// dbtest hands out a migrated database; emptying it (the iam_authz_readonly
	// role is cluster-global, so it goes too) lets the test watch runMigrate
	// build the schema itself.
	admin := dbtest.NewPostgres(t)
	if _, err := admin.Exec(context.Background(),
		`DROP SCHEMA public CASCADE; CREATE SCHEMA public; DROP ROLE iam_authz_readonly`); err != nil {
		t.Fatalf("empty the database: %v", err)
	}
	cc := admin.Config().ConnConfig
	url := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable",
		cc.User, cc.Password, cc.Host, cc.Port, cc.Database)
	t.Setenv("IAM_ADMIN_DATABASE_URL", url)

	// Act
	first := runMigrate(context.Background())
	second := runMigrate(context.Background())

	// Assert
	if first != nil || second != nil {
		t.Fatalf("runMigrate = %v, then %v; want nil both times", first, second)
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("open fresh database: %v", err)
	}
	t.Cleanup(pool.Close)
	var tables int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.tables WHERE table_name = 'permissions'`).Scan(&tables); err != nil {
		t.Fatalf("look up permissions table: %v", err)
	}
	if tables != 1 {
		t.Errorf("permissions tables = %d, want 1 after migrating", tables)
	}
}
