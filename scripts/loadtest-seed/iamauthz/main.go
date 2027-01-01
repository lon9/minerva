// Command loadtest-seed/iamauthz idempotently seeds IAM Authz's
// CheckPermission RPC with a stable target to load-test against
// (the loadtest-authz-checkpermission record (git history)): one permission, one
// basic role granting it, and a role binding for a fixed test principal
// (the "warm", L2-cache-hit scenario). With -principals N it additionally
// grants the same role to N freshly generated, distinct principal UUIDs and
// writes a JSON array of full CheckPermissionRequest payloads (one per
// principal) to cold-principals.json (ghz's --data-file cycles through a
// JSON array's elements round-robin across requests, substituting each
// element wholesale as the request message) for the "cold",
// guaranteed-L2-cache-miss scenario - each principal is only ever checked
// once across a load test run.
//
// With -distinct-roles K it additionally creates K distinct roles bound
// directly to one freshly generated principal within testProjectID, so a
// single CheckPermission call against that principal must resolve K
// distinct RoleIDs (services/iam/authz.Service.resolveEffectiveFromPostgres
// scans every role_bindings row in the project, so this raises the
// project's total distinct-role count for every cache-miss call, not only
// this principal's own) - the isolated case Fix B's GetByIDs batching
// targets, independent of the "many principals sharing one role" cold
// scenario above (which never exercises more than 1 distinct role).
//
// Usage: go run ./scripts/loadtest-seed/iamauthz <postgres-dsn> [-principals N] [-distinct-roles K]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

// Fixed IDs reused from the observability-phase8-benchmark record (git history)'s
// prior ad hoc seed script, for continuity across benchmark write-ups.
const (
	testProjectID     = "00000000-0000-0000-0000-0000000000e2"
	testPrincipalID   = "00000000-0000-0000-0000-0000000000a1"
	testService       = "loadtest"
	testPermissionKey = "loadtest.check"
	roleName          = "loadtest-role"
	coldPrincipalsOut = "scripts/loadtest-seed/iamauthz/cold-principals.json"
)

func main() {
	principals := flag.Int("principals", 0, "number of additional distinct principals to seed for the cold (L2-miss) scenario")
	distinctRoles := flag.Int("distinct-roles", 0, "number of distinct roles to bind to one fresh principal, to exercise the N+1 role-lookup path")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: loadtest-seed/iamauthz <postgres-dsn> [-principals N] [-distinct-roles K]")
		os.Exit(1)
	}

	if err := run(context.Background(), flag.Arg(0), *principals, *distinctRoles); err != nil {
		fmt.Fprintf(os.Stderr, "loadtest-seed/iamauthz: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dsn string, principalCount, distinctRoleCount int) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	permissions := repo.NewPermissionRepository(pool)
	roles := repo.NewRoleRepository(pool)
	roleBindings := repo.NewRoleBindingRepository(pool)

	bitIndex, err := ensurePermission(ctx, permissions)
	if err != nil {
		return err
	}

	roleID, err := ensureRole(ctx, roles, bitIndex)
	if err != nil {
		return err
	}

	if err := ensureRoleBinding(ctx, roleBindings, roleID, testPrincipalID); err != nil {
		return err
	}
	fmt.Printf("seeded warm scenario: project_id=%s principal_id=%s permission_key=%s\n", testProjectID, testPrincipalID, testPermissionKey)

	if principalCount > 0 {
		if err := seedColdPrincipals(ctx, roleBindings, roleID, principalCount); err != nil {
			return err
		}
		fmt.Printf("seeded %d cold-scenario principals into %s\n", principalCount, coldPrincipalsOut)
	}

	if distinctRoleCount > 0 {
		if err := seedDistinctRolesPrincipal(ctx, roles, roleBindings, bitIndex, distinctRoleCount); err != nil {
			return err
		}
	}

	return nil
}

func ensurePermission(ctx context.Context, permissions *repo.PermissionRepository) (int, error) {
	if bitIndex, ok, err := permissions.GetBitIndex(ctx, testService, testPermissionKey); err != nil {
		return 0, fmt.Errorf("get permission bit index: %w", err)
	} else if ok {
		return bitIndex, nil
	}

	bitIndex, err := permissions.NextBitIndex(ctx)
	if err != nil {
		return 0, fmt.Errorf("next bit index: %w", err)
	}
	if _, err := permissions.Create(ctx, testService, testPermissionKey, bitIndex, rbac.TierReader); err != nil {
		return 0, fmt.Errorf("create permission: %w", err)
	}
	return bitIndex, nil
}

func ensureRole(ctx context.Context, roles *repo.RoleRepository, bitIndex int) (string, error) {
	if role, err := roles.GetByName(ctx, roleName); err == nil {
		return role.ID, nil
	} else if !errors.Is(err, repo.ErrNotFound) {
		return "", fmt.Errorf("get role by name: %w", err)
	}

	id, err := roles.Create(ctx, repo.Role{
		Type:        "basic",
		Name:        roleName,
		Permissions: rbac.NewPermissionSet().WithBit(bitIndex),
	})
	if err != nil {
		return "", fmt.Errorf("create role: %w", err)
	}
	return id, nil
}

func ensureRoleBinding(ctx context.Context, roleBindings *repo.RoleBindingRepository, roleID, principalID string) error {
	_, err := roleBindings.Create(ctx, rbac.RoleBinding{
		ProjectID: testProjectID,
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: principalID},
		RoleID:    roleID,
	})
	if err != nil && !errors.Is(err, repo.ErrRoleBindingAlreadyExists) {
		return fmt.Errorf("create role binding for %s: %w", principalID, err)
	}
	return nil
}

// coldPrincipal mirrors iam_authz.proto's CheckPermissionRequest JSON shape
// exactly, so ghz's --data-file can substitute each array element wholesale
// as the request message.
type coldPrincipal struct {
	ProjectID string `json:"project_id"`
	Principal struct {
		PrincipalType string `json:"principal_type"`
		PrincipalID   string `json:"principal_id"`
	} `json:"principal"`
	PermissionKey string `json:"permission_key"`
}

func newColdPrincipal(principalID string) coldPrincipal {
	cp := coldPrincipal{ProjectID: testProjectID, PermissionKey: testPermissionKey}
	cp.Principal.PrincipalType = "PRINCIPAL_TYPE_USER"
	cp.Principal.PrincipalID = principalID
	return cp
}

// seedDistinctRolesPrincipal creates count distinct roles (only the first
// carries testPermissionKey's bit, the rest are empty - resolution must
// still fetch every one of them to compute the union) and binds all of them
// directly to one freshly generated principal within a freshly generated
// project (not the shared testProjectID - resolveEffectiveFromPostgres
// scans every role_bindings row in the *whole project*, so reusing
// testProjectID across repeated -distinct-roles invocations would keep
// accumulating roles from earlier runs and stop count from meaning what it
// says). Prints a ready-to-use CheckPermissionRequest JSON payload for a
// single-shot ghz run against that guaranteed-uncached, isolated pair.
func seedDistinctRolesPrincipal(ctx context.Context, roles *repo.RoleRepository, roleBindings *repo.RoleBindingRepository, bitIndex, count int) error {
	projectID := uuid.New().String()
	principalID := uuid.New().String()
	for i := 0; i < count; i++ {
		permissions := rbac.NewPermissionSet()
		if i == 0 {
			permissions = permissions.WithBit(bitIndex)
		}
		roleID, err := roles.Create(ctx, repo.Role{
			Type:        "basic",
			Name:        fmt.Sprintf("loadtest-distinct-role-%s-%d", principalID[:8], i),
			Permissions: permissions,
		})
		if err != nil {
			return fmt.Errorf("create distinct role %d: %w", i, err)
		}
		if _, err := roleBindings.Create(ctx, rbac.RoleBinding{
			ProjectID: projectID,
			Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: principalID},
			RoleID:    roleID,
		}); err != nil {
			return fmt.Errorf("bind distinct role %d: %w", i, err)
		}
	}

	cp := newColdPrincipal(principalID)
	cp.ProjectID = projectID
	payload, err := json.Marshal(cp)
	if err != nil {
		return fmt.Errorf("marshal distinct-roles payload: %w", err)
	}
	fmt.Printf("seeded %d distinct roles in isolated project_id=%s bound to principal_id=%s (guaranteed L2 miss on first use)\nrequest payload: %s\n", count, projectID, principalID, payload)
	return nil
}

func seedColdPrincipals(ctx context.Context, roleBindings *repo.RoleBindingRepository, roleID string, count int) error {
	principals := make([]coldPrincipal, 0, count)
	for i := 0; i < count; i++ {
		principalID := uuid.New().String()
		if err := ensureRoleBinding(ctx, roleBindings, roleID, principalID); err != nil {
			return err
		}
		principals = append(principals, newColdPrincipal(principalID))
	}

	data, err := json.Marshal(principals)
	if err != nil {
		return fmt.Errorf("marshal cold principals: %w", err)
	}
	if err := os.WriteFile(coldPrincipalsOut, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", coldPrincipalsOut, err)
	}
	return nil
}
