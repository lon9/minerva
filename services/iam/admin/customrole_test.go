package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeCustomRoleStore is an in-memory double for the subset of
// *repo.RoleRepository admin.CustomRoleService needs.
type fakeCustomRoleStore struct {
	expectedName string
	created      []repo.Role
	createID     string
	createErr    error

	getByID map[string]repo.Role
	getErr  error

	updateID    string
	updateName  string
	updatePerms rbac.PermissionSet
	updateErr   error

	deletedID string
	deleteErr error

	listRoles []repo.Role
	listToken string
	listErr   error
	listCalls []fakeRoleListCall
}

type fakeRoleListCall struct {
	projectID string
	pageSize  int
	pageToken string
}

func (f *fakeCustomRoleStore) Create(_ context.Context, role repo.Role) (string, error) {
	if f.createErr != nil {
		return "", f.createErr
	}
	f.created = append(f.created, role)
	return f.createID, nil
}

func (f *fakeCustomRoleStore) GetByID(_ context.Context, id string) (repo.Role, error) {
	if f.getErr != nil {
		return repo.Role{}, f.getErr
	}
	r, ok := f.getByID[id]
	if !ok {
		return repo.Role{}, repo.ErrNotFound
	}
	return r, nil
}

func (f *fakeCustomRoleStore) Update(_ context.Context, id, name string, permissions rbac.PermissionSet, expectedName string, _ rbac.PermissionSet) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	f.updateID, f.updateName, f.updatePerms = id, name, permissions
	f.expectedName = expectedName
	return nil
}

func (f *fakeCustomRoleStore) Delete(_ context.Context, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deletedID = id
	return nil
}

func (f *fakeCustomRoleStore) List(_ context.Context, projectID string, pageSize int, pageToken string) ([]repo.Role, string, error) {
	f.listCalls = append(f.listCalls, fakeRoleListCall{projectID: projectID, pageSize: pageSize, pageToken: pageToken})
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	return f.listRoles, f.listToken, nil
}

func TestCustomRoleService_CreateBuildsACustomRoleScopedToProjectID(t *testing.T) {
	// Arrange
	permissions := newFakePermissions()
	if _, err := permissions.Create(context.Background(), "application", "application.deploy", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("seed permission: %v", err)
	}
	store := &fakeCustomRoleStore{createID: "role-1", getByID: map[string]repo.Role{
		"role-1": {ID: "role-1", Type: "custom", Name: "deployer"},
	}}
	svc := admin.NewCustomRoleService(store, permissions, newFakeCacheInvalidator())

	// Act
	_, err := svc.Create(context.Background(), "project-1", "deployer", []string{"application.deploy"}, nil)

	// Assert
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(store.created) != 1 {
		t.Fatalf("expected exactly one repository create call, got %d", len(store.created))
	}
	created := store.created[0]
	if created.Type != "custom" || created.ProjectID == nil || *created.ProjectID != "project-1" || created.Name != "deployer" {
		t.Fatalf("unexpected role passed to repository: %+v", created)
	}
	if !created.Permissions.HasBit(0) {
		t.Fatalf("expected application.deploy's bit to be set, got %+v", created.Permissions)
	}
}

func TestCustomRoleService_CreatePropagatesUnknownPermissionKeyError(t *testing.T) {
	// Arrange: no permissions registered, so any key is unknown.
	permissions := newFakePermissions()
	store := &fakeCustomRoleStore{}
	svc := admin.NewCustomRoleService(store, permissions, newFakeCacheInvalidator())

	// Act
	_, err := svc.Create(context.Background(), "project-1", "deployer", []string{"application.deploy"}, nil)

	// Assert
	if err == nil {
		t.Fatal("expected an error for an unknown permission_key")
	}
	if len(store.created) != 0 {
		t.Fatalf("expected no repository create call, got %d", len(store.created))
	}
}

func TestCustomRoleService_CreatePropagatesRepositoryError(t *testing.T) {
	// Arrange
	wantErr := errors.New("duplicate name")
	store := &fakeCustomRoleStore{createErr: wantErr}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	_, err := svc.Create(context.Background(), "project-1", "deployer", nil, nil)

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestCustomRoleService_GetReturnsTheRepositoryRole(t *testing.T) {
	// Arrange: GetRole is generic across role kinds (iam_admin.proto
	// GetRoleRequest), not custom-only.
	want := repo.Role{ID: "role-1", Type: "basic", Name: "owner"}
	store := &fakeCustomRoleStore{getByID: map[string]repo.Role{"role-1": want}}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	got, err := svc.Get(context.Background(), "role-1")

	// Assert
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != want.ID || got.Type != want.Type {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestCustomRoleService_GetPropagatesNotFound(t *testing.T) {
	// Arrange
	store := &fakeCustomRoleStore{getByID: map[string]repo.Role{}}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	_, err := svc.Get(context.Background(), "missing")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestCustomRoleService_ListPassesThroughProjectIDPageSizeAndToken(t *testing.T) {
	// Arrange
	store := &fakeCustomRoleStore{}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	if _, _, err := svc.List(context.Background(), "project-1", 10, "page-token-1"); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	got := store.listCalls[0]
	if got.projectID != "project-1" || got.pageSize != 10 || got.pageToken != "page-token-1" {
		t.Fatalf("unexpected call: %+v", got)
	}
}

func TestCustomRoleService_ListAppliesDefaultPageSizeWhenUnspecified(t *testing.T) {
	// Arrange
	store := &fakeCustomRoleStore{}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	if _, _, err := svc.List(context.Background(), "", 0, ""); err != nil {
		t.Fatalf("List: %v", err)
	}

	// Assert
	if got := store.listCalls[0].pageSize; got <= 0 {
		t.Fatalf("expected a positive default page size, got %d", got)
	}
}

func TestCustomRoleService_UpdateOverwritesNameAndPermissionsThenInvalidatesCache(t *testing.T) {
	// Arrange: a custom role always belongs to exactly one project, so
	// updating its permission_bitmask only ever needs to invalidate that
	// project's L2 cache - unlike Group, there is no ancestor chain to walk.
	permissions := newFakePermissions()
	if _, err := permissions.Create(context.Background(), "application", "application.deploy", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("seed permission: %v", err)
	}
	projectID := "project-1"
	store := &fakeCustomRoleStore{getByID: map[string]repo.Role{
		"role-1": {ID: "role-1", Type: "custom", ProjectID: &projectID, Name: "deployer"},
	}}
	cache := newFakeCacheInvalidator()
	svc := admin.NewCustomRoleService(store, permissions, cache)

	// Act
	_, err := svc.Update(context.Background(), "role-1", "deployer-v2", []string{"application.deploy"}, admin.RoleETag(store.getByID["role-1"]))

	// Assert
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if store.updateID != "role-1" || store.updateName != "deployer-v2" || !store.updatePerms.HasBit(0) {
		t.Fatalf("unexpected update: id=%q name=%q perms=%+v", store.updateID, store.updateName, store.updatePerms)
	}
	if len(cache.invalidated) != 1 || cache.invalidated[0] != "project-1" {
		t.Fatalf("expected project-1 to be invalidated exactly once, got %v", cache.invalidated)
	}
}

func TestCustomRoleService_UpdateRejectsNonCustomRole(t *testing.T) {
	// Arrange: UpdateCustomRoleRequest must not be usable to silently
	// rewrite a basic/predefined (global) role.
	store := &fakeCustomRoleStore{getByID: map[string]repo.Role{
		"role-1": {ID: "role-1", Type: "basic", Name: "owner"},
	}}
	cache := newFakeCacheInvalidator()
	svc := admin.NewCustomRoleService(store, newFakePermissions(), cache)

	// Act
	_, err := svc.Update(context.Background(), "role-1", "owner-v2", nil, "")

	// Assert
	if err == nil {
		t.Fatal("expected an error when updating a non-custom role")
	}
	if store.updateID != "" {
		t.Fatalf("expected no repository update call, got id=%q", store.updateID)
	}
	if len(cache.invalidated) != 0 {
		t.Fatalf("expected no cache invalidation, got %v", cache.invalidated)
	}
}

func TestCustomRoleService_UpdatePropagatesGetNotFound(t *testing.T) {
	// Arrange
	store := &fakeCustomRoleStore{getByID: map[string]repo.Role{}}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	_, err := svc.Update(context.Background(), "missing", "name", nil, "")

	// Assert
	if !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("got err %v, want repo.ErrNotFound", err)
	}
}

func TestCustomRoleService_DeleteRemovesTheCustomRole(t *testing.T) {
	// Arrange
	store := &fakeCustomRoleStore{getByID: map[string]repo.Role{
		"role-1": {ID: "role-1", Type: "custom", Name: "deployer"},
	}}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	err := svc.Delete(context.Background(), "role-1")

	// Assert
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if store.deletedID != "role-1" {
		t.Fatalf("expected role-1 to be deleted, got %q", store.deletedID)
	}
}

func TestCustomRoleService_DeleteRejectsNonCustomRole(t *testing.T) {
	// Arrange
	store := &fakeCustomRoleStore{getByID: map[string]repo.Role{
		"role-1": {ID: "role-1", Type: "predefined", Name: "roles/application.viewer"},
	}}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	err := svc.Delete(context.Background(), "role-1")

	// Assert
	if err == nil {
		t.Fatal("expected an error when deleting a non-custom role")
	}
	if store.deletedID != "" {
		t.Fatalf("expected no repository delete call, got id=%q", store.deletedID)
	}
}

func TestCustomRoleService_DeletePropagatesRepositoryError(t *testing.T) {
	// Arrange: e.g. the roles.role_bindings FK RESTRICT rejecting deletion
	// of a role that still has active bindings.
	wantErr := errors.New("still referenced by role_bindings")
	store := &fakeCustomRoleStore{
		getByID:   map[string]repo.Role{"role-1": {ID: "role-1", Type: "custom", Name: "deployer"}},
		deleteErr: wantErr,
	}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())

	// Act
	err := svc.Delete(context.Background(), "role-1")

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestCustomRoleService_UpdateRefusesAStaleEtag(t *testing.T) {
	projectID := "project-1"
	store := &fakeCustomRoleStore{getByID: map[string]repo.Role{
		"role-1": {ID: "role-1", Type: "custom", ProjectID: &projectID, Name: "deployer"},
	}}
	svc := admin.NewCustomRoleService(store, newFakePermissions(), newFakeCacheInvalidator())
	stale := admin.RoleETag(repo.Role{Name: "deployer", Permissions: rbac.NewPermissionSet().WithBit(0)})

	_, err := svc.Update(context.Background(), "role-1", "deployer-v2", nil, stale)

	if !errors.Is(err, etag.ErrMismatch) {
		t.Fatalf("Update = %v, want etag.ErrMismatch", err)
	}
	if store.updateID != "" {
		t.Fatal("the repository was written despite a stale etag")
	}
}
