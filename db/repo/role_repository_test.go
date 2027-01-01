package repo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/rbac"
)

func TestRoleRepository_CreateAndGet(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	ps := rbac.NewPermissionSet().WithBit(0).WithBit(2)
	id, err := repository.Create(ctx, repo.Role{
		Type:        "basic",
		Name:        "owner",
		Permissions: ps,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := repository.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Type != "basic" || got.Name != "owner" || got.ProjectID != nil {
		t.Fatalf("unexpected role: %+v", got)
	}
	if !got.Permissions.HasBit(0) || !got.Permissions.HasBit(2) || got.Permissions.HasBit(1) {
		t.Fatalf("unexpected permission bitmask round-trip: %+v", got.Permissions)
	}
}

func TestRoleRepository_CreateCustomRequiresProjectID(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	_, err := repository.Create(ctx, repo.Role{
		Type:        "custom",
		Name:        "deployer",
		Permissions: rbac.NewPermissionSet(),
	})
	if err == nil {
		t.Fatal("expected custom role without project_id to be rejected")
	}
}

func TestRoleRepository_GetByName_returnsNotFoundWhenMissing(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	_, err := repository.GetByName(ctx, "owner")
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestRoleRepository_GetByName_findsBasicOrPredefinedRoleByName(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	ps := rbac.NewPermissionSet().WithBit(1)
	id, err := repository.Create(ctx, repo.Role{
		Type:        "predefined",
		Name:        "roles/application.viewer",
		Permissions: ps,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := repository.GetByName(ctx, "roles/application.viewer")
	if err != nil {
		t.Fatalf("GetByName: %v", err)
	}
	if got.ID != id || got.Type != "predefined" || !got.Permissions.HasBit(1) {
		t.Fatalf("unexpected role: %+v", got)
	}
}

func TestRoleRepository_UpdatePermissions_overwritesTheBitmask(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	id, err := repository.Create(ctx, repo.Role{
		Type:        "basic",
		Name:        "owner",
		Permissions: rbac.NewPermissionSet().WithBit(0),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	newPerms := rbac.NewPermissionSet().WithBit(0).WithBit(4)
	if err := repository.UpdatePermissions(ctx, id, newPerms); err != nil {
		t.Fatalf("UpdatePermissions: %v", err)
	}

	got, err := repository.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !got.Permissions.HasBit(0) || !got.Permissions.HasBit(4) {
		t.Fatalf("expected updated bitmask, got %+v", got.Permissions)
	}
}

func TestRoleRepository_UpdatePermissions_returnsNotFoundWhenMissing(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	err := repository.UpdatePermissions(ctx, "00000000-0000-0000-0000-000000000000", rbac.NewPermissionSet())
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestRoleRepository_Delete(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	id, err := repository.Create(ctx, repo.Role{
		Type:        "basic",
		Name:        "viewer",
		Permissions: rbac.NewPermissionSet(),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := repository.Delete(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}

	_, err = repository.GetByID(ctx, id)
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestRoleRepository_Update_overwritesNameAndBitmask(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	id, err := repository.Create(ctx, repo.Role{
		Type:        "custom",
		ProjectID:   new(testProjectID),
		Name:        "deployer",
		Permissions: rbac.NewPermissionSet().WithBit(0),
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	newPerms := rbac.NewPermissionSet().WithBit(3)
	if err := repository.Update(ctx, id, "deployer-v2", newPerms, "deployer", rbac.NewPermissionSet().WithBit(0)); err != nil {
		t.Fatalf("Update: %v", err)
	}

	got, err := repository.GetByID(ctx, id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != "deployer-v2" || got.Permissions.HasBit(0) || !got.Permissions.HasBit(3) {
		t.Fatalf("unexpected role after update: %+v", got)
	}
}

func TestRoleRepository_Update_returnsNotFoundWhenMissing(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	err := repository.Update(ctx, "00000000-0000-0000-0000-000000000000", "new-name", rbac.NewPermissionSet(), "old-name", rbac.NewPermissionSet())
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestRoleRepository_List_unspecifiedProjectIDReturnsOnlyGlobalRoles(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	// ADR-0028: the schema migration itself seeds the 3 basic roles
	// (admin/writer/reader), so a freshly migrated DB already has global
	// roles before this test creates its own.
	globalID, err := repository.Create(ctx, repo.Role{Type: "basic", Name: "example-global-role", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create global role: %v", err)
	}
	if _, err := repository.Create(ctx, repo.Role{Type: "custom", ProjectID: new(testProjectID), Name: "deployer", Permissions: rbac.NewPermissionSet()}); err != nil {
		t.Fatalf("create custom role: %v", err)
	}

	page, nextPageToken, err := repository.List(ctx, "", 10, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := map[string]bool{}
	for _, r := range page {
		got[r.ID] = true
	}
	const wantGlobalRoleCount = 4 // 3 migration-seeded basic roles + this test's own
	if !got[globalID] || len(got) != wantGlobalRoleCount {
		t.Fatalf("expected the migration-seeded basic roles plus this test's global role only, got %+v", page)
	}
	if nextPageToken != "" {
		t.Fatalf("expected empty next_page_token when the page isn't full, got %q", nextPageToken)
	}
}

func TestRoleRepository_List_projectIDReturnsGlobalAndThatProjectsCustomRoles(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	const otherProjectID = "00000000-0000-0000-0000-000000000040"

	globalID, err := repository.Create(ctx, repo.Role{Type: "basic", Name: "example-global-role", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create global role: %v", err)
	}
	customID, err := repository.Create(ctx, repo.Role{Type: "custom", ProjectID: new(testProjectID), Name: "deployer", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create custom role: %v", err)
	}
	if _, err := repository.Create(ctx, repo.Role{Type: "custom", ProjectID: new(otherProjectID), Name: "other-deployer", Permissions: rbac.NewPermissionSet()}); err != nil {
		t.Fatalf("create other-project custom role: %v", err)
	}

	page, _, err := repository.List(ctx, testProjectID, 10, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := map[string]bool{}
	for _, r := range page {
		got[r.ID] = true
	}
	// 3 migration-seeded basic roles (ADR-0028) + this test's own global role
	// + the project's one custom role.
	const wantRoleCount = 5
	if !got[globalID] || !got[customID] || len(got) != wantRoleCount {
		t.Fatalf("expected the migration-seeded basic roles, this test's global role, and the project's custom role only, got %+v", page)
	}
}

// TestRoleRepository_MigrationSeedsBasicRoles guards ADR-0028 (existence
// guarantee) and its follow-up rename to scout/tactician/strategos: the
// three basic roles must exist under their current names as soon as the
// schema is migrated, independent of whether any service has run the
// explicit Operator permission/role-grant seed job yet
// (docs/adr/0028-rename-basic-roles-and-seed-via-migration.md).
func TestRoleRepository_MigrationSeedsBasicRoles(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	for _, name := range []string{"strategos", "tactician", "scout"} {
		got, err := repository.GetByName(ctx, name)
		if err != nil {
			t.Fatalf("GetByName(%q): %v", name, err)
		}
		if got.Type != "basic" || got.ProjectID != nil {
			t.Fatalf("expected a global basic role named %q, got %+v", name, got)
		}
	}
}

func TestRoleRepository_GetByIDs_returnsMatchingRoles(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	id1, err := repository.Create(ctx, repo.Role{Type: "basic", Name: "role-one", Permissions: rbac.NewPermissionSet().WithBit(0)})
	if err != nil {
		t.Fatalf("create role-one: %v", err)
	}
	id2, err := repository.Create(ctx, repo.Role{Type: "basic", Name: "role-two", Permissions: rbac.NewPermissionSet().WithBit(1)})
	if err != nil {
		t.Fatalf("create role-two: %v", err)
	}

	got, err := repository.GetByIDs(ctx, []string{id1, id2})
	if err != nil {
		t.Fatalf("GetByIDs: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d roles, want 2", len(got))
	}
	byID := map[string]repo.Role{got[0].ID: got[0], got[1].ID: got[1]}
	if byID[id1].Name != "role-one" || byID[id2].Name != "role-two" {
		t.Fatalf("unexpected roles: %+v", got)
	}
}

func TestRoleRepository_GetByIDs_emptyIDsReturnsEmptyWithoutError(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	got, err := repository.GetByIDs(ctx, nil)
	if err != nil {
		t.Fatalf("GetByIDs(nil): %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d roles, want 0", len(got))
	}
}

func TestRoleRepository_GetByIDs_omitsNonexistentIDsWithoutError(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	repository := repo.NewRoleRepository(pool)

	id, err := repository.Create(ctx, repo.Role{Type: "basic", Name: "role-real", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := repository.GetByIDs(ctx, []string{id, "00000000-0000-0000-0000-000000000000"})
	if err != nil {
		t.Fatalf("GetByIDs: %v", err)
	}
	if len(got) != 1 || got[0].ID != id {
		t.Fatalf("got %+v, want exactly one role matching %q", got, id)
	}
}

func TestRoleRepository_Delete_returnsErrRoleInUseWhileABindingReferencesIt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)
	bindings := repo.NewRoleBindingRepository(pool)

	roleID, err := roles.Create(ctx, repo.Role{Type: "custom", ProjectID: new(testProjectID), Name: "in-use", Permissions: rbac.NewPermissionSet()})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	if _, err := bindings.Create(ctx, rbac.RoleBinding{
		ProjectID: testProjectID,
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "00000000-0000-0000-0000-0000000000a1"},
		RoleID:    roleID,
	}); err != nil {
		t.Fatalf("create binding: %v", err)
	}

	// Act
	err = roles.Delete(ctx, roleID)

	// Assert
	if !errors.Is(err, repo.ErrRoleInUse) {
		t.Fatalf("err = %v, want repo.ErrRoleInUse", err)
	}
}

// A taken name must be told apart from a database failure: IAM Admin answers
// AlreadyExists for it.
func TestRoleRepository_returnsRoleAlreadyExistsForATakenCustomRoleName(t *testing.T) {
	ctx := context.Background()
	r := repo.NewRoleRepository(dbtest.NewPostgres(t))
	project := "11111111-1111-1111-1111-111111111111"
	custom := func(name string) repo.Role {
		return repo.Role{Type: "custom", ProjectID: &project, Name: name, Permissions: rbac.NewPermissionSet()}
	}
	if _, err := r.Create(ctx, custom("taken")); err != nil {
		t.Fatalf("create: %v", err)
	}
	other, err := r.Create(ctx, custom("other"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	_, createErr := r.Create(ctx, custom("taken"))
	updateErr := r.Update(ctx, other, "taken", rbac.NewPermissionSet(), "other", rbac.NewPermissionSet())

	for op, err := range map[string]error{"Create": createErr, "Update": updateErr} {
		if !errors.Is(err, repo.ErrRoleAlreadyExists) {
			t.Errorf("%s: err = %v, want ErrRoleAlreadyExists", op, err)
		}
	}
}

// The values the caller's etag was checked against are part of the write.
func TestRoleRepository_Update_refusesAChangedRole(t *testing.T) {
	ctx := context.Background()
	repository := repo.NewRoleRepository(dbtest.NewPostgres(t))
	read := rbac.NewPermissionSet().WithBit(0)
	id, err := repository.Create(ctx, repo.Role{Type: "custom", ProjectID: new(testProjectID), Name: "deployer", Permissions: read})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := repository.Update(ctx, id, "deployer", read.WithBit(1), "deployer", read); err != nil {
		t.Fatalf("first Update: %v", err)
	}

	err = repository.Update(ctx, id, "deployer", read.WithBit(2), "deployer", read)

	if !errors.Is(err, etag.ErrMismatch) {
		t.Fatalf("Update = %v, want etag.ErrMismatch", err)
	}
}

func TestRoleRepository_CreateKeepsTheLabels(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	roles := repo.NewRoleRepository(pool)

	id, err := roles.Create(ctx, repo.Role{Type: "custom", ProjectID: new(testProjectID), Name: "managed", Labels: map[string]string{"paas.dev/managed-by": "console"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := roles.GetByID(ctx, id)
	if err != nil || got.Labels["paas.dev/managed-by"] != "console" {
		t.Fatalf("GetByID labels = %v (err %v)", got.Labels, err)
	}
	listed, _, err := roles.List(ctx, testProjectID, 200, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, r := range listed {
		if r.ID == id && r.Labels["paas.dev/managed-by"] != "console" {
			t.Fatalf("List labels = %v", r.Labels)
		}
	}
}
