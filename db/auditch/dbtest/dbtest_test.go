package dbtest_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db/auditch/dbtest"
)

// audit-log-design.md 7章「実装着手前の検証」/ TODO Phase 1: a single node with
// its built-in Keeper must run the same ON CLUSTER DDL as production. If this
// fails, DDL must instead be run against each replica individually.
func TestOnClusterDDLRunsOnSingleNodeWithBuiltInKeeper(t *testing.T) {
	// Arrange
	srv := dbtest.NewClickHouse(t)
	admin := srv.Conn(t, dbtest.AdminUser, dbtest.AdminPassword)
	ctx := context.Background()

	// Act
	err := admin.Exec(ctx, `CREATE DATABASE IF NOT EXISTS smoke ON CLUSTER '{cluster}'`)

	// Assert
	if err != nil {
		t.Fatalf("ON CLUSTER DDL failed: %v", err)
	}
	var n uint64
	if err := admin.QueryRow(ctx, `SELECT count() FROM system.databases WHERE name = 'smoke'`).Scan(&n); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if n != 1 {
		t.Fatalf("database smoke exists %d times, want 1", n)
	}
}

func TestReplicatedTableRunsOnSingleNodeWithBuiltInKeeper(t *testing.T) {
	// Arrange
	srv := dbtest.NewClickHouse(t)
	admin := srv.Conn(t, dbtest.AdminUser, dbtest.AdminPassword)
	ctx := context.Background()

	// Act
	err := admin.Exec(ctx, `
		CREATE TABLE default.smoke_replicated ON CLUSTER '{cluster}' (id UInt64)
		ENGINE = ReplicatedReplacingMergeTree('/clickhouse/tables/{shard}/smoke_replicated', '{replica}')
		ORDER BY id`)

	// Assert
	if err != nil {
		t.Fatalf("Replicated table DDL failed: %v", err)
	}
}
