package repo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

func TestPermissionRepository_CreateAndList(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	if _, err := repository.Create(ctx, "iam", "user.get", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("create user.get: %v", err)
	}
	if _, err := repository.Create(ctx, "iam", "user.list", 1, rbac.TierAdmin); err != nil {
		t.Fatalf("create user.list: %v", err)
	}

	entries, err := repository.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	catalog, err := rbac.NewCatalog(entries)
	if err != nil {
		t.Fatalf("build catalog from listed entries: %v", err)
	}

	ps, err := catalog.ToPermissionSet([]string{"user.get"})
	if err != nil {
		t.Fatalf("ToPermissionSet: %v", err)
	}
	allowed, err := catalog.Allows(ps, "user.get")
	if err != nil {
		t.Fatalf("Allows: %v", err)
	}
	if !allowed {
		t.Fatal("expected user.get to be allowed")
	}
	allowed, err = catalog.Allows(ps, "user.list")
	if err != nil {
		t.Fatalf("Allows: %v", err)
	}
	if allowed {
		t.Fatal("expected user.list not to be allowed")
	}
}

func TestPermissionRepository_List_IncludesService(t *testing.T) {
	// Arrange: ListPermissions (web-console-implementation-todo.md Phase 3
	// /iam/roles permission picker) needs to group permissions by their
	// registering service, so List must surface it alongside permission_key.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	if _, err := repository.Create(ctx, "application", "application.deploy", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := repository.Create(ctx, "iam", "user.get", 1, rbac.TierAdmin); err != nil {
		t.Fatalf("create: %v", err)
	}

	// Act
	entries, err := repository.List(ctx)

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	byKey := make(map[string]string, len(entries))
	for _, e := range entries {
		byKey[e.PermissionKey] = e.Service
	}
	if byKey["application.deploy"] != "application" {
		t.Fatalf("expected application.deploy's service to be %q, got %q", "application", byKey["application.deploy"])
	}
	if byKey["user.get"] != "iam" {
		t.Fatalf("expected user.get's service to be %q, got %q", "iam", byKey["user.get"])
	}
}

func TestPermissionRepository_GetBitIndex_returnsFalseWhenMissing(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	_, ok, err := repository.GetBitIndex(ctx, "iam", "user.get")
	if err != nil {
		t.Fatalf("GetBitIndex: %v", err)
	}
	if ok {
		t.Fatal("expected ok=false for unregistered permission")
	}
}

func TestPermissionRepository_GetBitIndex_returnsAssignedBitIndex(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	if _, err := repository.Create(ctx, "iam", "user.get", 3, rbac.TierAdmin); err != nil {
		t.Fatalf("create: %v", err)
	}

	bitIndex, ok, err := repository.GetBitIndex(ctx, "iam", "user.get")
	if err != nil {
		t.Fatalf("GetBitIndex: %v", err)
	}
	if !ok || bitIndex != 3 {
		t.Fatalf("expected (3, true), got (%d, %v)", bitIndex, ok)
	}
}

func TestPermissionRepository_NextBitIndex_startsAtZero(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	next, err := repository.NextBitIndex(ctx)
	if err != nil {
		t.Fatalf("NextBitIndex: %v", err)
	}
	if next != 0 {
		t.Fatalf("expected 0, got %d", next)
	}
}

func TestPermissionRepository_NextBitIndex_isOnePastTheHighestAssigned(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	if _, err := repository.Create(ctx, "iam", "user.get", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := repository.Create(ctx, "iam", "user.list", 1, rbac.TierAdmin); err != nil {
		t.Fatalf("create: %v", err)
	}

	next, err := repository.NextBitIndex(ctx)
	if err != nil {
		t.Fatalf("NextBitIndex: %v", err)
	}
	if next != 2 {
		t.Fatalf("expected 2, got %d", next)
	}
}

func TestPermissionRepository_NextBitIndex_neverReusesADeprecatedBitIndex(t *testing.T) {
	// bit_index is never reused even after the permission holding it is
	// deprecated (design doc 9) — a stale cached bitmask must never come to
	// mean a different permission.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	if _, err := repository.Create(ctx, "iam", "user.get", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE permissions SET deprecated = true WHERE permission_key = 'user.get'`); err != nil {
		t.Fatalf("deprecate: %v", err)
	}

	next, err := repository.NextBitIndex(ctx)
	if err != nil {
		t.Fatalf("NextBitIndex: %v", err)
	}
	if next != 1 {
		t.Fatalf("expected 1 (bit 0 stays retired), got %d", next)
	}
}

func TestPermissionRepository_ListIncludesTier(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	if _, err := repository.Create(ctx, "project", "project.read", 0, rbac.TierReader); err != nil {
		t.Fatalf("create: %v", err)
	}

	entries, err := repository.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 1 || entries[0].Tier != rbac.TierReader {
		t.Fatalf("expected a single reader-tier entry, got %+v", entries)
	}
}

func TestPermissionRepository_UpdateTier_changesTierWithoutTouchingBitIndex(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	if _, err := repository.Create(ctx, "project", "project.read", 5, rbac.TierAdmin); err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := repository.UpdateTier(ctx, "project", "project.read", rbac.TierReader); err != nil {
		t.Fatalf("UpdateTier: %v", err)
	}

	tier, ok, err := repository.GetTier(ctx, "project", "project.read")
	if err != nil {
		t.Fatalf("GetTier: %v", err)
	}
	if !ok || tier != rbac.TierReader {
		t.Fatalf("expected (reader, true), got (%v, %v)", tier, ok)
	}
	bitIndex, ok, err := repository.GetBitIndex(ctx, "project", "project.read")
	if err != nil {
		t.Fatalf("GetBitIndex: %v", err)
	}
	if !ok || bitIndex != 5 {
		t.Fatalf("expected bit_index to stay 5 after UpdateTier, got (%d, %v)", bitIndex, ok)
	}
}

func TestPermissionRepository_UpdateTier_returnsNotFoundWhenMissing(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	err := repository.UpdateTier(ctx, "project", "project.read", rbac.TierReader)
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestPermissionRepository_ListExcludesDeprecated(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewPermissionRepository(pool)

	if _, err := repository.Create(ctx, "iam", "user.get", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE permissions SET deprecated = true WHERE permission_key = 'user.get'`); err != nil {
		t.Fatalf("deprecate: %v", err)
	}

	entries, err := repository.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected deprecated permission to be excluded, got %v", entries)
	}
}
