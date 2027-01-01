package db_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db"
	"github.com/lon9/minerva/db/internal/dbtestutil"
)

// Migration 000021 moves service_accounts.hydra_client_id into
// hydra_client_credentials_bindings (ADR-0063 Decision 4). Existing
// ServiceAccounts must keep their client id (backfill), accounts without one
// must get no binding row, and the down migration must restore the column.
func TestMigration000021_BackfillsHydraClientIDsInBothDirections(t *testing.T) {
	ctx := context.Background()
	pool := dbtestutil.NewPostgres(t, "iam_test", func(dsn string) error { return db.MigrateTo(dsn, 20) })
	dsn := pool.Config().ConnString()

	var withClientID, withoutClientID string
	if err := pool.QueryRow(ctx,
		`INSERT INTO service_accounts (project_id, name, hydra_client_id)
		 VALUES ('00000000-0000-0000-0000-000000000001', 'with-client', 'hydra-client-1') RETURNING id`,
	).Scan(&withClientID); err != nil {
		t.Fatalf("seed account with client: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO service_accounts (project_id, name)
		 VALUES ('00000000-0000-0000-0000-000000000001', 'without-client') RETURNING id`,
	).Scan(&withoutClientID); err != nil {
		t.Fatalf("seed account without client: %v", err)
	}

	// Up: the client id moves to the binding table and the column is gone.
	if err := db.MigrateTo(dsn, 21); err != nil {
		t.Fatalf("migrate to 21: %v", err)
	}

	var gotClientID string
	if err := pool.QueryRow(ctx,
		`SELECT hydra_client_id FROM hydra_client_credentials_bindings WHERE service_account_id = $1`, withClientID,
	).Scan(&gotClientID); err != nil {
		t.Fatalf("read backfilled binding: %v", err)
	}
	if gotClientID != "hydra-client-1" {
		t.Fatalf("backfilled hydra_client_id = %q, want hydra-client-1", gotClientID)
	}

	var bindingsForUnbound int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM hydra_client_credentials_bindings WHERE service_account_id = $1`, withoutClientID,
	).Scan(&bindingsForUnbound); err != nil {
		t.Fatalf("count bindings for account without client: %v", err)
	}
	if bindingsForUnbound != 0 {
		t.Fatalf("account without a client got %d binding rows, want 0", bindingsForUnbound)
	}

	var columnExists bool
	if err := pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.columns
		 WHERE table_name = 'service_accounts' AND column_name = 'hydra_client_id')`,
	).Scan(&columnExists); err != nil {
		t.Fatalf("check column: %v", err)
	}
	if columnExists {
		t.Fatal("service_accounts.hydra_client_id still exists after migration 21")
	}

	// Down: the column is restored from the bindings.
	if err := db.MigrateTo(dsn, 20); err != nil {
		t.Fatalf("migrate back to 20: %v", err)
	}
	var restored *string
	if err := pool.QueryRow(ctx,
		`SELECT hydra_client_id FROM service_accounts WHERE id = $1`, withClientID,
	).Scan(&restored); err != nil {
		t.Fatalf("read restored column: %v", err)
	}
	if restored == nil || *restored != "hydra-client-1" {
		t.Fatalf("restored hydra_client_id = %v, want hydra-client-1", restored)
	}
	var restoredUnbound *string
	if err := pool.QueryRow(ctx,
		`SELECT hydra_client_id FROM service_accounts WHERE id = $1`, withoutClientID,
	).Scan(&restoredUnbound); err != nil {
		t.Fatalf("read restored column for account without client: %v", err)
	}
	if restoredUnbound != nil {
		t.Fatalf("account without a client got hydra_client_id %q after down, want NULL", *restoredUnbound)
	}
}
