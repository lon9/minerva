package db_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
)

// Verifies the constraints called out explicitly in
// docs/todo/iam-implementation-todo.md Phase 2 ("制約のテスト"): roles.project_id
// vs custom-role consistency, role_bindings' UNIQUE constraint, and
// permissions' bit_index/permission_key UNIQUE constraints.

func TestPermissionsUniqueServiceAndKey(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	_, err := pool.Exec(ctx, `INSERT INTO permissions (service, permission_key, bit_index) VALUES ('iam', 'user.get', 0)`)
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}

	_, err = pool.Exec(ctx, `INSERT INTO permissions (service, permission_key, bit_index) VALUES ('iam', 'user.get', 1)`)
	if err == nil {
		t.Fatal("expected duplicate (service, permission_key) to be rejected")
	}
}

func TestPermissionsUniqueBitIndex(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	_, err := pool.Exec(ctx, `INSERT INTO permissions (service, permission_key, bit_index) VALUES ('iam', 'user.get', 0)`)
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}

	_, err = pool.Exec(ctx, `INSERT INTO permissions (service, permission_key, bit_index) VALUES ('iam', 'user.list', 0)`)
	if err == nil {
		t.Fatal("expected duplicate bit_index to be rejected")
	}
}

func TestRolesCustomRequiresProjectID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	_, err := pool.Exec(ctx, `INSERT INTO roles (type, project_id, name, permission_bitmask) VALUES ('custom', NULL, 'deployer', '')`)
	if err == nil {
		t.Fatal("expected custom role without project_id to be rejected")
	}
}

func TestRolesBasicForbidsProjectID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	projectID := "00000000-0000-0000-0000-000000000001"
	_, err := pool.Exec(ctx, `INSERT INTO roles (type, project_id, name, permission_bitmask) VALUES ('basic', $1, 'owner', '')`, projectID)
	if err == nil {
		t.Fatal("expected basic role with project_id to be rejected")
	}
}

func TestProjectAccessRequestsStatusAllowsWithdrawn(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	var roleID string
	if err := pool.QueryRow(ctx, `INSERT INTO roles (type, name, permission_bitmask) VALUES ('basic', $1, '') RETURNING id`, t.Name()+"-role").Scan(&roleID); err != nil {
		t.Fatalf("insert fixture role: %v", err)
	}
	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "withdrawn-status@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	projectID := "00000000-0000-0000-0000-000000000030"
	_, err := pool.Exec(ctx,
		`INSERT INTO project_access_requests (project_id, requester_principal_type, requester_principal_id, requested_role_id, status)
		 VALUES ($1, 'user', $2, $3, 'withdrawn')`,
		projectID, userID, roleID,
	)
	if err != nil {
		t.Fatalf("expected 'withdrawn' status to be accepted by the CHECK constraint: %v", err)
	}
}

func TestRolesCustomNameUniquePerProject(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	projectID := "00000000-0000-0000-0000-000000000002"
	_, err := pool.Exec(ctx, `INSERT INTO roles (type, project_id, name, permission_bitmask) VALUES ('custom', $1, 'deployer', '')`, projectID)
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}

	_, err = pool.Exec(ctx, `INSERT INTO roles (type, project_id, name, permission_bitmask) VALUES ('custom', $1, 'deployer', '')`, projectID)
	if err == nil {
		t.Fatal("expected duplicate (project_id, name) custom role to be rejected")
	}
}

func TestRoleBindingsUniqueConstraint(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	var roleID string
	err := pool.QueryRow(ctx, `INSERT INTO roles (type, project_id, name, permission_bitmask) VALUES ('basic', NULL, 'viewer', '') RETURNING id`).Scan(&roleID)
	if err != nil {
		t.Fatalf("insert role: %v", err)
	}

	projectID := "00000000-0000-0000-0000-000000000003"
	principalID := "00000000-0000-0000-0000-0000000000aa"

	_, err = pool.Exec(ctx, `INSERT INTO role_bindings (project_id, principal_type, principal_id, role_id) VALUES ($1, 'user', $2, $3)`, projectID, principalID, roleID)
	if err != nil {
		t.Fatalf("first insert: %v", err)
	}

	_, err = pool.Exec(ctx, `INSERT INTO role_bindings (project_id, principal_type, principal_id, role_id) VALUES ($1, 'user', $2, $3)`, projectID, principalID, roleID)
	if err == nil {
		t.Fatal("expected duplicate (project_id, principal_type, principal_id, role_id) to be rejected")
	}
}

// platform_operators (design doc 10, Phase 10): independent of the
// role_bindings/permissions tables checked above - see ADR-0017.

func TestPlatformOperatorsRequiresExistingUser(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	_, err := pool.Exec(ctx, `INSERT INTO platform_operators (user_id) VALUES ('00000000-0000-0000-0000-000000000099')`)
	if err == nil {
		t.Fatal("expected platform_operators insert with nonexistent user_id to be rejected")
	}
}

func TestPlatformOperatorsRejectsUnknownRole(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING id`, "op3@example.com").Scan(&userID); err != nil {
		t.Fatalf("insert fixture user: %v", err)
	}

	_, err := pool.Exec(ctx, `INSERT INTO platform_operators (user_id, role) VALUES ($1, 'superadmin')`, userID)
	if err == nil {
		t.Fatal("expected platform_operators insert with unknown role to be rejected")
	}
}
