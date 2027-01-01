package admin_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeRoleService is an in-memory double for the subset of
// *admin.CustomRoleService the Connect handler needs.
type fakeRoleService struct {
	err error

	createRole      repo.Role
	gotCreateProj   string
	gotCreateName   string
	gotCreateKeys   []string
	gotCreateLabels map[string]string

	updateRole    repo.Role
	gotUpdateID   string
	gotUpdateName string
	gotUpdateKeys []string
	gotUpdateEtag string

	gotDeleteID string

	getRole  repo.Role
	gotGetID string

	listResult       []repo.Role
	listNextToken    string
	gotListProjectID string
}

func (f *fakeRoleService) Create(_ context.Context, projectID, name string, permissionKeys []string, labels map[string]string) (repo.Role, error) {
	f.gotCreateLabels = labels
	f.gotCreateProj, f.gotCreateName, f.gotCreateKeys = projectID, name, permissionKeys
	if f.err != nil {
		return repo.Role{}, f.err
	}
	return f.createRole, nil
}

func (f *fakeRoleService) Get(_ context.Context, id string) (repo.Role, error) {
	f.gotGetID = id
	if f.err != nil {
		return repo.Role{}, f.err
	}
	return f.getRole, nil
}

func (f *fakeRoleService) List(_ context.Context, projectID string, _ int, _ string) ([]repo.Role, string, error) {
	f.gotListProjectID = projectID
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listResult, f.listNextToken, nil
}

func (f *fakeRoleService) Update(_ context.Context, id, name string, permissionKeys []string, tag string) (repo.Role, error) {
	f.gotUpdateID, f.gotUpdateName, f.gotUpdateKeys, f.gotUpdateEtag = id, name, permissionKeys, tag
	if f.err != nil {
		return repo.Role{}, f.err
	}
	return f.updateRole, nil
}

func (f *fakeRoleService) Delete(_ context.Context, id string) error {
	f.gotDeleteID = id
	return f.err
}

// fakePermissionCatalogReader is an in-memory double for the
// permissionCatalogReader interface the Connect handler uses to translate a
// repo.Role's permission_bitmask back into permission_keys (design doc 9:
// permission_bitmask never crosses the proto boundary).
type fakePermissionCatalogReader struct {
	entries []rbac.CatalogEntry
	err     error
}

func (f *fakePermissionCatalogReader) List(_ context.Context) ([]rbac.CatalogEntry, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.entries, nil
}

func newRoleTestServer(roles *fakeRoleService, permissions *fakePermissionCatalogReader, authz *fakePermissionChecker) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, roles, nil, permissions, nil, authz)
}

func rolePermissionCatalog() *fakePermissionCatalogReader {
	return &fakePermissionCatalogReader{entries: []rbac.CatalogEntry{
		{PermissionKey: "application.deploy", BitIndex: 0},
		{PermissionKey: "application.view", BitIndex: 1},
	}}
}

func TestServer_CreateCustomRole_TranslatesPermissionKeysBothWays(t *testing.T) {
	// Arrange
	permissions := rolePermissionCatalog()
	role := repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1"), Name: "deployer", Permissions: rbac.NewPermissionSet().WithBit(0)}
	roles := &fakeRoleService{createRole: role}
	authz := newAllowAllPermissionChecker()
	s := newRoleTestServer(roles, permissions, authz)

	// Act
	resp, err := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateCustomRoleRequest{
		ProjectId:      "proj-1",
		Name:           "deployer",
		PermissionKeys: []string{"application.deploy"},
	})))

	// Assert
	if err != nil {
		t.Fatalf("CreateCustomRole: %v", err)
	}
	if len(roles.gotCreateKeys) != 1 || roles.gotCreateKeys[0] != "application.deploy" {
		t.Fatalf("Create called with keys %v, want [application.deploy]", roles.gotCreateKeys)
	}
	if resp.GetRoleId() != "role-1" || resp.GetType() != iamv1.RoleType_ROLE_TYPE_CUSTOM || resp.GetProjectId() != "proj-1" {
		t.Fatalf("resp = %+v, want role-1/CUSTOM/proj-1", resp)
	}
	if len(resp.GetPermissionKeys()) != 1 || resp.GetPermissionKeys()[0] != "application.deploy" {
		t.Fatalf("resp.PermissionKeys = %v, want [application.deploy] (bitmask must never cross the proto boundary as-is)", resp.GetPermissionKeys())
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleCreate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleCreate)
	}
}

func TestServer_CreateCustomRole_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newDenyAllPermissionChecker())

	// Act
	_, err := s.CreateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateCustomRoleRequest{ProjectId: "proj-1", Name: "deployer"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if roles.gotCreateProj != "" {
		t.Fatalf("expected Create not to be called, but project_id was %q", roles.gotCreateProj)
	}
}

var (
	roleNameMask = &fieldmaskpb.FieldMask{Paths: []string{"name"}}
	roleKeysMask = &fieldmaskpb.FieldMask{Paths: []string{"permission_keys"}}
	roleFullMask = &fieldmaskpb.FieldMask{Paths: []string{"name", "permission_keys"}}
)

func TestServer_UpdateCustomRole_KeepsTheFieldsTheMaskDoesNotName(t *testing.T) {
	existing := repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1"), Name: "old-name", Permissions: rbac.PermissionSet{}}
	tests := []struct {
		name     string
		resource *iamv1.Role
		mask     *fieldmaskpb.FieldMask
		wantName string
		wantKeys []string
	}{
		{"name only keeps the keys", &iamv1.Role{Name: "new-name", PermissionKeys: []string{"application.deploy"}}, roleNameMask, "new-name", nil},
		{"keys only keeps the name", &iamv1.Role{Name: "ignored", PermissionKeys: []string{"application.deploy"}}, roleKeysMask, "old-name", []string{"application.deploy"}},
		{"both are replaced", &iamv1.Role{Name: "new-name", PermissionKeys: []string{"application.deploy"}}, roleFullMask, "new-name", []string{"application.deploy"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			roles := &fakeRoleService{getRole: existing, updateRole: existing}
			s := newRoleTestServer(roles, rolePermissionCatalog(), newAllowAllPermissionChecker())
			tt.resource.Etag = admin.RoleETag(existing)

			// Act
			_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{
				RoleId: "role-1", Resource: tt.resource, UpdateMask: tt.mask,
			})))

			// Assert
			if err != nil {
				t.Fatalf("UpdateCustomRole: %v", err)
			}
			if roles.gotUpdateName != tt.wantName || !slices.Equal(roles.gotUpdateKeys, tt.wantKeys) {
				t.Errorf("Update called with name=%q keys=%v, want name=%q keys=%v", roles.gotUpdateName, roles.gotUpdateKeys, tt.wantName, tt.wantKeys)
			}
		})
	}
}

func TestServer_UpdateCustomRole_RefusesAMaskThatNamesNothingOrSomethingElse(t *testing.T) {
	for name, mask := range map[string]*fieldmaskpb.FieldMask{
		"no mask":      nil,
		"empty mask":   {},
		"unknown path": {Paths: []string{"nme"}},
		"role type":    {Paths: []string{"type"}},
	} {
		t.Run(name, func(t *testing.T) {
			roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}}
			s := newRoleTestServer(roles, rolePermissionCatalog(), newAllowAllPermissionChecker())

			_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{
				RoleId: "role-1", Resource: &iamv1.Role{Name: "x"}, UpdateMask: mask,
			})))

			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want CodeInvalidArgument", err)
			}
			if roles.gotUpdateID != "" {
				t.Errorf("Update was called despite the refusal")
			}
		})
	}
}

func TestServer_UpdateCustomRole_MapsRoleNotCustomToInvalidArgument(t *testing.T) {
	// Arrange: Get (used by the authz guard's project lookup) fails with the
	// same ErrRoleNotCustom Update itself would - the guard must surface it
	// through connectError, still resulting in CodeInvalidArgument.
	roles := &fakeRoleService{err: admin.ErrRoleNotCustom}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newAllowAllPermissionChecker())

	// Act
	_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{RoleId: "role-1", Resource: &iamv1.Role{Name: "x", Etag: admin.RoleETag(roles.getRole)}, UpdateMask: roleNameMask})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want a connect.Error with CodeInvalidArgument", err)
	}
}

func TestServer_UpdateCustomRole_ChecksPermissionAgainstTheRolesProject(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}}
	authz := newAllowAllPermissionChecker()
	s := newRoleTestServer(roles, rolePermissionCatalog(), authz)

	// Act
	_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{RoleId: "role-1", Resource: &iamv1.Role{Name: "x", Etag: admin.RoleETag(roles.getRole)}, UpdateMask: roleNameMask})))

	// Assert
	if err != nil {
		t.Fatalf("UpdateCustomRole: %v", err)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleUpdate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleUpdate)
	}
}

func TestServer_UpdateCustomRole_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newDenyAllPermissionChecker())

	// Act
	_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{RoleId: "role-1", Resource: &iamv1.Role{Name: "x", Etag: admin.RoleETag(roles.getRole)}, UpdateMask: roleNameMask})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if roles.gotUpdateID != "" {
		t.Fatalf("expected Update not to be called, but it was called with %q", roles.gotUpdateID)
	}
}

func TestServer_DeleteCustomRole_TranslatesRequest(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}}
	authz := newAllowAllPermissionChecker()
	s := newRoleTestServer(roles, rolePermissionCatalog(), authz)

	// Act
	_, err := s.DeleteCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteCustomRoleRequest{RoleId: "role-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteCustomRole: %v", err)
	}
	if roles.gotDeleteID != "role-1" {
		t.Fatalf("Delete called with %q, want role-1", roles.gotDeleteID)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleDelete {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleDelete)
	}
}

func TestServer_DeleteCustomRole_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newDenyAllPermissionChecker())

	// Act
	_, err := s.DeleteCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteCustomRoleRequest{RoleId: "role-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if roles.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", roles.gotDeleteID)
	}
}

func TestServer_GetRole_MapsNotFoundToConnectCodeNotFound(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{err: repo.ErrNotFound}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newAllowAllPermissionChecker())

	// Act
	_, err := s.GetRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetRoleRequest{RoleId: "missing"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeNotFound {
		t.Fatalf("err = %v, want a connect.Error with CodeNotFound", err)
	}
}

// A basic/predefined role has no ProjectID (design doc 4) - it's global
// catalog data, not a Tenant Project secret, so GetRole must stay readable
// without a permission check, exactly like requireRolePermission already
// skips UpdateCustomRole/DeleteCustomRole's guard for the same case.
func TestServer_GetRole_SkipsPermissionCheckForGlobalRole(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "basic", Name: "owner"}}
	authz := newDenyAllPermissionChecker()
	s := newRoleTestServer(roles, rolePermissionCatalog(), authz)

	// Act
	resp, err := s.GetRole(connecttest.WithRequest(t, context.Background(), &iamv1.GetRoleRequest{RoleId: "role-1"}))

	// Assert
	if err != nil {
		t.Fatalf("GetRole: %v", err)
	}
	if resp.GetRoleId() != "role-1" {
		t.Fatalf("resp.Id = %q, want role-1", resp.GetRoleId())
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called for a global role, but it was called %d times", authz.Calls)
	}
}

func TestServer_GetRole_ChecksReadPermissionAgainstACustomRolesProject(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}}
	authz := newAllowAllPermissionChecker()
	s := newRoleTestServer(roles, rolePermissionCatalog(), authz)

	// Act
	_, err := s.GetRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetRoleRequest{RoleId: "role-1"})))

	// Assert
	if err != nil {
		t.Fatalf("GetRole: %v", err)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleRead {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleRead)
	}
}

func TestServer_GetRole_DeniesWhenCheckPermissionDisallowsForACustomRole(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newDenyAllPermissionChecker())

	// Act
	_, err := s.GetRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetRoleRequest{RoleId: "role-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestServer_ListRoles_TranslatesEachRolesPermissionKeys(t *testing.T) {
	// Arrange: an empty ProjectId returns only global basic/predefined roles
	// (db/repo/role_repository.go's List doc comment) - no Tenant Project
	// data is exposed, so this listing stays ungated, exactly like GetRole's
	// global-role case.
	permissions := rolePermissionCatalog()
	roles := &fakeRoleService{listResult: []repo.Role{
		{ID: "role-1", Type: "basic", Permissions: rbac.NewPermissionSet().WithBit(0)},
		{ID: "role-2", Type: "predefined", Permissions: rbac.NewPermissionSet().WithBit(1)},
	}, listNextToken: "next"}
	authz := newDenyAllPermissionChecker()
	s := newRoleTestServer(roles, permissions, authz)

	// Act
	resp, err := s.ListRoles(connecttest.WithRequest(t, context.Background(), &iamv1.ListRolesRequest{}))

	// Assert
	if err != nil {
		t.Fatalf("ListRoles: %v", err)
	}
	if len(resp.GetRoles()) != 2 || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 2 roles and next_page_token=next", resp)
	}
	if resp.GetRoles()[0].GetPermissionKeys()[0] != "application.deploy" {
		t.Fatalf("roles[0].PermissionKeys = %v, want [application.deploy]", resp.GetRoles()[0].GetPermissionKeys())
	}
	if resp.GetRoles()[1].GetPermissionKeys()[0] != "application.view" {
		t.Fatalf("roles[1].PermissionKeys = %v, want [application.view]", resp.GetRoles()[1].GetPermissionKeys())
	}
	if authz.Calls != 0 {
		t.Fatalf("expected CheckPermission not to be called for an empty project_id, but it was called %d times", authz.Calls)
	}
}

func TestServer_ListRoles_ChecksReadPermissionWhenScopedToAProject(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{listResult: []repo.Role{{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}}}
	authz := newAllowAllPermissionChecker()
	s := newRoleTestServer(roles, rolePermissionCatalog(), authz)

	// Act
	_, err := s.ListRoles(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListRolesRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListRoles: %v", err)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionRoleRead {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionRoleRead)
	}
}

func TestServer_ListRoles_FallsBackToGlobalRolesWhenCheckPermissionDisallowsForAProjectScopedListing(t *testing.T) {
	// Arrange: a caller who lacks PermissionRoleRead on proj-1 - most
	// commonly because IAM's permission catalog has never been seeded yet,
	// which leaves every basic role's permission set empty and so denies
	// every permission to everyone (the exact chicken-and-egg this fallback
	// exists to avoid: you can't discover the "strategos" role to grant it
	// to anyone if merely listing roles requires already holding a role).
	roles := &fakeRoleService{listResult: []repo.Role{{ID: "role-1", Type: "basic"}}}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newDenyAllPermissionChecker())

	// Act
	resp, err := s.ListRoles(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListRolesRequest{ProjectId: "proj-1"})))

	// Assert: no error, the global/basic roles still come back, and the
	// underlying List call was made without proj-1 - the project's own
	// custom roles are the only thing withheld, not the basic/predefined
	// ones (which carry no Tenant Project data, same rationale as the
	// already-ungated project_id=="" case).
	if err != nil {
		t.Fatalf("ListRoles: %v", err)
	}
	if len(resp.GetRoles()) != 1 {
		t.Fatalf("resp.Roles = %+v, want 1 role", resp.GetRoles())
	}
	if roles.gotListProjectID != "" {
		t.Fatalf("List called with project_id %q, want \"\" (global-only fallback)", roles.gotListProjectID)
	}
}

func TestServer_DeleteCustomRole_MapsRoleInUseToFailedPrecondition(t *testing.T) {
	// Arrange
	roles := &fakeRoleService{getRole: repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1")}, err: repo.ErrRoleInUse}
	s := newRoleTestServer(roles, rolePermissionCatalog(), newAllowAllPermissionChecker())

	// Act
	_, err := s.DeleteCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteCustomRoleRequest{RoleId: "role-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want a connect.Error with CodeFailedPrecondition", err)
	}
}

func TestServer_UpdateCustomRole_RefusesAMissingOrStaleEtag(t *testing.T) {
	existing := repo.Role{ID: "role-1", Type: "custom", ProjectID: new("proj-1"), Name: "deployer"}
	tests := []struct {
		name string
		tag  string
		want connect.Code
	}{
		{"missing", "", connect.CodeInvalidArgument},
		{"stale", admin.RoleETag(repo.Role{Name: "older"}), connect.CodeAborted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			roles := &fakeRoleService{getRole: existing}
			s := newRoleTestServer(roles, rolePermissionCatalog(), newAllowAllPermissionChecker())

			_, err := s.UpdateCustomRole(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.UpdateCustomRoleRequest{
				RoleId: "role-1", Resource: &iamv1.Role{Name: "x", Etag: tt.tag}, UpdateMask: roleNameMask,
			})))

			if connect.CodeOf(err) != tt.want {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if roles.gotUpdateID != "" {
				t.Error("Update was called despite the refusal")
			}
		})
	}
}
