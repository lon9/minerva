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
	t.Setenv("ORGANIZATION_ADMIN_DATABASE_URL", "")

	// Act
	err := runMigrate(context.Background())

	// Assert
	if err == nil || !strings.Contains(err.Error(), "ORGANIZATION_ADMIN_DATABASE_URL") {
		t.Fatalf("err = %v, want one naming ORGANIZATION_ADMIN_DATABASE_URL", err)
	}
}

func TestRunMigrateReturnsWithoutMigratingWhenTheContextIsAlreadyCancelled(t *testing.T) {
	// Arrange
	t.Setenv("ORGANIZATION_ADMIN_DATABASE_URL", "postgres://u:p@127.0.0.1:1/organization?sslmode=disable")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	err := runMigrate(ctx)

	// Assert
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestRunMigrateNeverEchoesTheDatabasePasswordOfAMalformedURL(t *testing.T) {
	// Arrange
	t.Setenv("ORGANIZATION_ADMIN_DATABASE_URL", "postgres://organization:pgs3cret@host:notaport/db")

	// Act
	err := runMigrate(context.Background())

	// Assert
	if err == nil || strings.Contains(err.Error(), "pgs3cret") {
		t.Fatalf("err = %v, want a failure that does not carry the password", err)
	}
}

func TestRunMigrateBuildsTheSchemaInAnEmptyDatabaseAndIsRepeatable(t *testing.T) {
	// Arrange
	admin := dbtest.NewPostgres(t)
	if _, err := admin.Exec(context.Background(),
		`DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatalf("empty the database: %v", err)
	}
	cc := admin.Config().ConnConfig
	url := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable",
		cc.User, cc.Password, cc.Host, cc.Port, cc.Database)
	t.Setenv("ORGANIZATION_ADMIN_DATABASE_URL", url)

	// Act
	first := runMigrate(context.Background())
	second := runMigrate(context.Background())

	// Assert
	if first != nil || second != nil {
		t.Fatalf("runMigrate = %v, then %v; want nil both times", first, second)
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(pool.Close)
	var tables int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.tables WHERE table_name = 'organization_members'`).Scan(&tables); err != nil {
		t.Fatalf("look up organization_members: %v", err)
	}
	if tables != 1 {
		t.Errorf("organization_members tables = %d, want 1 after migrating", tables)
	}
}
