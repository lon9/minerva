package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	auditdbtest "github.com/lon9/minerva/db/audit/dbtest"
	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
	"github.com/lon9/minerva/pkg/observability"
)

// migrateDSN is the migration user's DSN. It names no database: the `audit`
// database is created by the first migration, so a DSN that selects it would
// fail the connection check (docker-compose.yml, .env.example).
func migrateDSN(t *testing.T, ch *chdbtest.Server) string {
	t.Helper()
	u, err := url.Parse(ch.DSN(chdbtest.MigrateUser, chdbtest.MigratePassword))
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	u.Path = ""
	return u.String()
}

// freshPostgresURL creates an empty database beside the migrated one dbtest
// hands out, so a test can watch runMigrate build the schema itself.
func freshPostgresURL(t *testing.T, pg *pgxpool.Pool) string {
	t.Helper()
	if _, err := pg.Exec(context.Background(), `CREATE DATABASE audit_fresh`); err != nil {
		t.Fatalf("create fresh database: %v", err)
	}
	cc := pg.Config().ConnConfig
	return fmt.Sprintf("postgres://%s:%s@%s:%d/audit_fresh?sslmode=disable",
		cc.User, cc.Password, cc.Host, cc.Port)
}

// recordedClickHouseMigrations counts the versions the applier has recorded in
// the Postgres state table at databaseURL.
func recordedClickHouseMigrations(t *testing.T, databaseURL string) int {
	t.Helper()
	state, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	t.Cleanup(state.Close)
	var recorded int
	if err := state.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_clickhouse_schema_migrations`).Scan(&recorded); err != nil {
		t.Fatalf("read migration state: %v", err)
	}
	return recorded
}

func TestRunMigrateBuildsBothSchemasAndTheRuntimeUserCanThenRead(t *testing.T) {
	// Arrange
	pg := auditdbtest.NewPostgres(t)
	ch := chdbtest.NewClickHouse(t)
	cfg := migrateConfig{DatabaseURL: freshPostgresURL(t, pg), ClickHouseMigrateDSN: migrateDSN(t, ch)}
	var logs bytes.Buffer

	// Act
	err := runMigrate(context.Background(), observability.NewLogger(&logs), cfg)

	// Assert: Postgres metadata schema, then the ClickHouse events table.
	if err != nil {
		t.Fatalf("runMigrate: %v", err)
	}
	if recorded := recordedClickHouseMigrations(t, cfg.DatabaseURL); recorded == 0 {
		t.Fatal("no ClickHouse migration was recorded as applied")
	}
	runtime := ch.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	if err := runtime.Exec(context.Background(), `SELECT count() FROM audit.audit_events`); err != nil {
		t.Fatalf("runtime user cannot read audit.audit_events: %v", err)
	}
	if strings.Contains(logs.String(), chdbtest.MigratePassword+"@") {
		t.Fatalf("logs leak a connection string: %s", logs.String())
	}
}

func TestRunMigrateIsIdempotent(t *testing.T) {
	// Arrange: a Job retried by Kubernetes (or run on every helm upgrade).
	pg := auditdbtest.NewPostgres(t)
	ch := chdbtest.NewClickHouse(t)
	cfg := migrateConfig{DatabaseURL: freshPostgresURL(t, pg), ClickHouseMigrateDSN: migrateDSN(t, ch)}
	if err := runMigrate(context.Background(), observability.NewLogger(&bytes.Buffer{}), cfg); err != nil {
		t.Fatalf("first runMigrate: %v", err)
	}

	// Act
	err := runMigrate(context.Background(), observability.NewLogger(&bytes.Buffer{}), cfg)

	// Assert
	if err != nil {
		t.Fatalf("second runMigrate: %v", err)
	}
}

func TestRunMigrateFailsWithoutDDLPrivilegeAndCreatesNothing(t *testing.T) {
	// Arrange: the runtime user, which has no DDL privilege, wired in by mistake.
	pg := auditdbtest.NewPostgres(t)
	ch := chdbtest.NewClickHouse(t)
	u, err := url.Parse(ch.DSN(chdbtest.RuntimeUser, chdbtest.RuntimePassword))
	if err != nil {
		t.Fatalf("parse dsn: %v", err)
	}
	u.Path = ""
	cfg := migrateConfig{DatabaseURL: freshPostgresURL(t, pg), ClickHouseMigrateDSN: u.String()}

	// Act
	err = runMigrate(context.Background(), observability.NewLogger(&bytes.Buffer{}), cfg)

	// Assert: it failed in the ClickHouse DDL step, not earlier, and left no
	// trace: no `audit` database, and no migration recorded as applied.
	if err == nil || !strings.Contains(err.Error(), "migrate clickhouse") {
		t.Fatalf("runMigrate = %v, want a %q failure", err, "migrate clickhouse")
	}
	if strings.Contains(err.Error(), chdbtest.RuntimePassword+"@") {
		t.Fatalf("error leaks a connection string: %v", err)
	}
	var databases uint64
	admin := ch.Conn(t, chdbtest.AdminUser, chdbtest.AdminPassword)
	if err := admin.QueryRow(context.Background(),
		`SELECT count() FROM system.databases WHERE name = 'audit'`).Scan(&databases); err != nil {
		t.Fatalf("count databases: %v", err)
	}
	if databases != 0 {
		t.Fatalf("audit database exists after a failed migrate, want none")
	}
	if recorded := recordedClickHouseMigrations(t, cfg.DatabaseURL); recorded != 0 {
		t.Fatalf("recorded ClickHouse migrations = %d after a failed migrate, want 0", recorded)
	}
}

func TestRunMigrateNeverEchoesAMalformedDSNPassword(t *testing.T) {
	// Arrange: a real Postgres, so the ClickHouse case gets past the Postgres
	// step and actually exercises the ClickHouse DSN handling.
	pg := auditdbtest.NewPostgres(t)
	validPostgresURL := freshPostgresURL(t, pg)
	tests := []struct {
		name  string
		cfg   migrateConfig
		stage string
	}{
		{"postgres url", migrateConfig{
			DatabaseURL:          "postgres://audit:pgs3cret@host:notaport/db",
			ClickHouseMigrateDSN: testMigrateDSN,
		}, "migrate postgres"},
		{"clickhouse dsn", migrateConfig{
			DatabaseURL:          validPostgresURL,
			ClickHouseMigrateDSN: "clickhouse://audit_migrate:chs3cret@host:notaport",
		}, "connect clickhouse"},
		// Valid syntax, nothing listening: the failure comes from the connection
		// attempt itself, which is where a driver error could echo the password.
		{"unreachable postgres", migrateConfig{
			DatabaseURL:          "postgres://audit:pgs3cret@127.0.0.1:1/db?sslmode=disable",
			ClickHouseMigrateDSN: testMigrateDSN,
		}, "migrate postgres"},
		{"unreachable clickhouse", migrateConfig{
			DatabaseURL:          validPostgresURL,
			ClickHouseMigrateDSN: "clickhouse://audit_migrate:chs3cret@127.0.0.1:1",
		}, "connect clickhouse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			err := runMigrate(context.Background(), observability.NewLogger(&bytes.Buffer{}), tt.cfg)

			// Assert: it failed in the stage under test, without the password.
			if err == nil || !strings.Contains(err.Error(), tt.stage) {
				t.Fatalf("runMigrate = %v, want a %q failure", err, tt.stage)
			}
			for _, secret := range []string{"pgs3cret", "chs3cret"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaks a password: %v", err)
				}
			}
		})
	}
}

func TestExecuteRejectsUnknownSubcommandsAndExtraArguments(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"unknown subcommand", []string{"drop"}},
		{"migrate with an argument", []string{"migrate", "--force"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange: valid env, so only the arguments can be at fault.
			setEnv(t, map[string]string{
				"AUDIT_ADMIN_DATABASE_URL":     testDatabaseURL,
				"AUDIT_CLICKHOUSE_DSN":         testDSN,
				"AUDIT_CLICKHOUSE_MIGRATE_DSN": testMigrateDSN,
			})

			// Act
			err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), tt.args)

			// Assert
			if err == nil || !strings.Contains(err.Error(), "usage") {
				t.Fatalf("execute(%v) = %v, want a usage error", tt.args, err)
			}
		})
	}
}

func TestExecuteMigrateReadsTheMigrateConfigNotTheServeConfig(t *testing.T) {
	// Arrange: everything the serve path needs is set, the migrate DSN is not.
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL": testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":     testDSN,
	})

	// Act
	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), []string{"migrate"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_CLICKHOUSE_MIGRATE_DSN") {
		t.Fatalf("execute(migrate) = %v, want a missing AUDIT_CLICKHOUSE_MIGRATE_DSN error", err)
	}
}

func TestExecuteWithoutArgumentsServes(t *testing.T) {
	// Arrange: no config at all, so serving fails at config load — which proves
	// the no-argument path reaches run rather than migrate.
	setEnv(t, nil)

	// Act
	err := execute(context.Background(), observability.NewLogger(&bytes.Buffer{}), nil)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_ADMIN_DATABASE_URL") {
		t.Fatalf("execute(nil) = %v, want run's missing AUDIT_ADMIN_DATABASE_URL error", err)
	}
}

func TestRunMigrateStopsWithoutMigratingWhenTheContextIsAlreadyCancelled(t *testing.T) {
	// Arrange: a Job whose SIGTERM arrived before it got going. Nothing should
	// be touched, and it must report the cancellation.
	pg := auditdbtest.NewPostgres(t)
	ch := chdbtest.NewClickHouse(t)
	cfg := migrateConfig{DatabaseURL: freshPostgresURL(t, pg), ClickHouseMigrateDSN: migrateDSN(t, ch)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	err := runMigrate(ctx, observability.NewLogger(&bytes.Buffer{}), cfg)

	// Assert
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runMigrate = %v, want it to wrap context.Canceled", err)
	}
	var table *string
	fresh, perr := pgxpool.New(context.Background(), cfg.DatabaseURL)
	if perr != nil {
		t.Fatalf("open fresh postgres: %v", perr)
	}
	t.Cleanup(fresh.Close)
	if err := fresh.QueryRow(context.Background(),
		`SELECT to_regclass('audit_retention_policies')::text`).Scan(&table); err != nil {
		t.Fatalf("look up table: %v", err)
	}
	if table != nil {
		t.Fatalf("postgres was migrated despite the cancelled context: %s", *table)
	}
}
