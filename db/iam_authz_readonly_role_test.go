package db_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
)

// Verifies the read-only Postgres role IAM Authz connects with (design doc
// 6.3, "IAM AuthzのDB接続とGRANT設計"): SELECT-only on the tables its
// authorization resolution reads, and no access at all - not even SELECT -
// to IAM Admin's management tables. This is the defense-in-depth boundary
// docs/todo/iam-implementation-todo.md Phase 8 calls out separately from the
// application-level DB connection split.

const iamAuthzReadonlyRole = "iam_authz_readonly"

func TestIAMAuthzReadonlyRole_IsNoLogin(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	var canLogin bool
	err := pool.QueryRow(ctx, `SELECT rolcanlogin FROM pg_roles WHERE rolname = $1`, iamAuthzReadonlyRole).Scan(&canLogin)
	if err != nil {
		t.Fatalf("query pg_roles: %v", err)
	}
	if canLogin {
		t.Fatal("iam_authz_readonly.rolcanlogin = true, want false (NOLOGIN): real credentials are provisioned per-environment via the secret manager, not baked into the migration")
	}
}

func TestIAMAuthzReadonlyRole_CanSelectAuthzResolutionTables(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	tables := []string{"role_bindings", "roles", "permissions", "groups", "group_members"}
	for _, table := range tables {
		var canSelect bool
		err := pool.QueryRow(ctx, `SELECT has_table_privilege($1, $2, 'SELECT')`, iamAuthzReadonlyRole, table).Scan(&canSelect)
		if err != nil {
			t.Fatalf("has_table_privilege(%q): %v", table, err)
		}
		if !canSelect {
			t.Errorf("iam_authz_readonly cannot SELECT %q, want SELECT granted (needed to recompute effective permissions)", table)
		}
	}
}

// TestIAMAuthzReadonlyRole_CanSelectTheStateAndEnablementTables covers the
// tables the cache-miss masking reads (ADR-0090 project_states, ADR-0100
// project_service_enablements): without SELECT, every cache miss would fail
// closed for a role that is not a superuser.
func TestIAMAuthzReadonlyRole_CanSelectTheStateAndEnablementTables(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	for _, table := range []string{"project_states", "project_service_enablements"} {
		var canSelect bool
		if err := pool.QueryRow(ctx, `SELECT has_table_privilege($1, $2, 'SELECT')`, iamAuthzReadonlyRole, table).Scan(&canSelect); err != nil {
			t.Fatalf("has_table_privilege(%q): %v", table, err)
		}
		if !canSelect {
			t.Errorf("iam_authz_readonly cannot SELECT %q, want SELECT granted", table)
		}
		for _, priv := range []string{"INSERT", "UPDATE", "DELETE"} {
			var can bool
			if err := pool.QueryRow(ctx, `SELECT has_table_privilege($1, $2, $3)`, iamAuthzReadonlyRole, table, priv).Scan(&can); err != nil {
				t.Fatalf("has_table_privilege(%q, %q): %v", table, priv, err)
			}
			if can {
				t.Errorf("iam_authz_readonly has %s on %q, want none", priv, table)
			}
		}
	}
}

// TestIAMAuthzReadonlyRole_CanReadOnlyTheLifecycleColumnsOfTrustedSystemServices:
// OPT_IN masking needs which services are OPT_IN, nothing else in the registry
// (service account ids, grantors, operator endpoints).
func TestIAMAuthzReadonlyRole_CanReadOnlyTheLifecycleColumnsOfTrustedSystemServices(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	tests := []struct {
		column string
		want   bool
	}{
		{"service_name", true},
		{"enablement", true},
		{"operator_endpoint", false},
		{"granted_by", false},
	}
	for _, tc := range tests {
		var can bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, 'trusted_system_services', $2, 'SELECT')`, iamAuthzReadonlyRole, tc.column).Scan(&can); err != nil {
			t.Fatalf("has_column_privilege(%q): %v", tc.column, err)
		}
		if can != tc.want {
			t.Errorf("iam_authz_readonly SELECT on trusted_system_services.%s = %v, want %v", tc.column, can, tc.want)
		}
	}
}

func TestIAMAuthzReadonlyRole_CannotWriteAuthzResolutionTables(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	tables := []string{"role_bindings", "roles", "permissions", "groups", "group_members"}
	privileges := []string{"INSERT", "UPDATE", "DELETE"}
	for _, table := range tables {
		for _, priv := range privileges {
			var can bool
			err := pool.QueryRow(ctx, `SELECT has_table_privilege($1, $2, $3)`, iamAuthzReadonlyRole, table, priv).Scan(&can)
			if err != nil {
				t.Fatalf("has_table_privilege(%q, %q): %v", table, priv, err)
			}
			if can {
				t.Errorf("iam_authz_readonly has %s on %q, want none: IAM Authz must be read-only even on the tables it can query", priv, table)
			}
		}
	}
}

// TestIAMAuthzReadonlyRole_HasNoAccessToManagementTables guards the
// exclusion design doc 6.3 explicitly calls out: users, user_external_identities,
// service_accounts, and identity_providers belong to IAM Admin, not to IAM
// Authz's authorization resolution.
func TestIAMAuthzReadonlyRole_HasNoAccessToManagementTables(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	tables := []string{"users", "user_external_identities", "service_accounts", "identity_providers"}
	privileges := []string{"SELECT", "INSERT", "UPDATE", "DELETE"}
	for _, table := range tables {
		for _, priv := range privileges {
			var can bool
			err := pool.QueryRow(ctx, `SELECT has_table_privilege($1, $2, $3)`, iamAuthzReadonlyRole, table, priv).Scan(&can)
			if err != nil {
				t.Fatalf("has_table_privilege(%q, %q): %v", table, priv, err)
			}
			if can {
				t.Errorf("iam_authz_readonly has %s on %q, want none: management tables belong to IAM Admin only", priv, table)
			}
		}
	}
}

// TestIAMAuthzReadonlyRole_CanReadOnlyTheDeactivationColumnsOfUsers covers
// ADR-0139: Authz denies deactivated users, so it reads users.id and
// users.deactivated_at, and nothing else of the users table (no email).
func TestIAMAuthzReadonlyRole_CanReadOnlyTheDeactivationColumnsOfUsers(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	for column, want := range map[string]bool{"id": true, "deactivated_at": true, "email": false} {
		var can bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, 'users', $2, 'SELECT')`, iamAuthzReadonlyRole, column).Scan(&can); err != nil {
			t.Fatalf("has_column_privilege(%q): %v", column, err)
		}
		if can != want {
			t.Errorf("iam_authz_readonly SELECT on users.%s = %v, want %v", column, can, want)
		}
	}
}
