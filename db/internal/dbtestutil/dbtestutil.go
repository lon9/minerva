// Package dbtestutil holds the testcontainers-based Postgres bootstrap
// shared by every db/*/dbtest package: start a disposable, migrated Postgres
// instance and hand back a connection pool, tearing both down via
// t.Cleanup. It is internal to db/ since it is wiring for those packages,
// not a public testing API.
package dbtestutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// ExternalPostgresEnv names the environment variable that points the tests at an
// already running Postgres server instead of a testcontainers container. Its value is a
// postgres:// URL of a role that may CREATE DATABASE. It is for places where Docker is
// unavailable, such as a minerva workspace that reaches a Postgres Application of its
// Environment (ADR-0174).
const ExternalPostgresEnv = "MINERVA_TEST_POSTGRES_URL"

// maxIdentifierLength is the longest name Postgres keeps for a database.
const maxIdentifierLength = 63

// NewPostgres starts a disposable Postgres container named dbName (used as
// its database, username, and password alike, matching every db/*/dbtest
// package's own convention), migrates it with migrate, and returns a
// connection pool to it. The container and pool are torn down automatically
// via t.Cleanup.
//
// When ExternalPostgresEnv is set, no container is started: the test gets its own freshly
// created database on that server, dropped again by t.Cleanup.
func NewPostgres(t testing.TB, dbName string, migrate func(dsn string) error) *pgxpool.Pool {
	t.Helper()
	if admin := os.Getenv(ExternalPostgresEnv); admin != "" {
		return newExternalPostgres(t, admin, dbName, migrate)
	}
	ctx := context.Background()

	container, err := tcpostgres.Run(ctx, "postgres:18-alpine",
		tcpostgres.WithDatabase(dbName),
		tcpostgres.WithUsername(dbName),
		tcpostgres.WithPassword(dbName),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
		),
	)
	if err != nil {
		t.Fatalf("dbtest: start postgres container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("dbtest: terminate postgres container: %v", err)
		}
	})

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("dbtest: connection string: %v", err)
	}

	if err := migrate(dsn); err != nil {
		t.Fatalf("dbtest: migrate: %v", err)
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("dbtest: open pool: %v", err)
	}
	t.Cleanup(pool.Close)

	return pool
}

// newExternalPostgres creates a uniquely named database on the server at adminURL, migrates
// it and returns a pool; t.Cleanup closes the pool and drops the database.
func newExternalPostgres(t testing.TB, adminURL, dbName string, migrate func(dsn string) error) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	name := uniqueDatabaseName(dbName)
	dsn, err := databaseURL(adminURL, name)
	if err != nil {
		t.Fatalf("dbtest: %s: %v", ExternalPostgresEnv, err)
	}

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("dbtest: connect to %s: %v", ExternalPostgresEnv, err)
	}
	defer admin.Close(ctx)
	quoted := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quoted); err != nil {
		t.Fatalf("dbtest: create database %s: %v", name, err)
	}

	var pool *pgxpool.Pool
	t.Cleanup(func() {
		if pool != nil {
			pool.Close()
		}
		conn, err := pgx.Connect(context.Background(), adminURL)
		if err != nil {
			t.Logf("dbtest: connect to drop %s: %v", name, err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), "DROP DATABASE IF EXISTS "+quoted+" WITH (FORCE)"); err != nil {
			t.Logf("dbtest: drop database %s: %v", name, err)
		}
	})

	if err := migrate(dsn); err != nil {
		t.Fatalf("dbtest: migrate: %v", err)
	}
	pool, err = pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("dbtest: open pool: %v", err)
	}
	return pool
}

// uniqueDatabaseName returns prefix plus a random suffix, short enough for a Postgres
// identifier, so tests running in parallel never share a database.
func uniqueDatabaseName(prefix string) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("dbtest: random name: %v", err))
	}
	name := prefix + "_" + hex.EncodeToString(b)
	if len(name) > maxIdentifierLength {
		name = name[len(name)-maxIdentifierLength:]
	}
	return name
}

// databaseURL returns rawURL with its database replaced by name.
func databaseURL(rawURL, name string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("want a postgres:// URL with a host")
	}
	u.Path = "/" + name
	return u.String(), nil
}
