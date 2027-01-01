package admin_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeCatalogService is an in-memory double for the subset of
// *admin.CatalogService the Connect handler needs. RegisterPermission/
// RegisterPredefinedRole moved to IamPlatformAdminService's PlatformServer
// (ADR-0022, connect_platform_admin_test.go); RegisterCatalog/GetRoleByName
// are here so a *fakeCatalogService also satisfies SeedIAMPermissions's
// basicRoleRegistrar and InitializeServiceCatalog's needs when PlatformServer
// calls them through s.catalog (ADR-0029).
type fakeCatalogService struct {
	err error

	gotRegisterService string
	gotRegisterKey     string
	gotRegisterTier    rbac.Tier

	registeredRole    repo.Role
	gotPredefinedName string
	gotPredefinedKeys []string

	registered []string // permission_keys passed to RegisterPermission, in call order

	registerCatalogErr   error
	registerCatalogCalls []registerCatalogCall
	getRoleByNameErr     error
	getRoleByNameResult  repo.Role
	gotGetRoleByNameArg  string
}

func (f *fakeCatalogService) RegisterPermission(_ context.Context, service, permissionKey string, tier rbac.Tier) error {
	f.gotRegisterService, f.gotRegisterKey, f.gotRegisterTier = service, permissionKey, tier
	f.registered = append(f.registered, permissionKey)
	return f.err
}

func (f *fakeCatalogService) RegisterPredefinedRole(_ context.Context, name string, permissionKeys []string) (repo.Role, error) {
	f.gotPredefinedName, f.gotPredefinedKeys = name, permissionKeys
	if f.err != nil {
		return repo.Role{}, f.err
	}
	return f.registeredRole, nil
}

func (f *fakeCatalogService) RegisterCatalog(_ context.Context, service string, specs []rbac.PermissionSpec, predefinedRoles []rbac.PredefinedRoleSpec) error {
	f.registerCatalogCalls = append(f.registerCatalogCalls, registerCatalogCall{service: service, specs: specs, predefinedRoles: predefinedRoles})
	return f.registerCatalogErr
}

func (f *fakeCatalogService) GetRoleByName(_ context.Context, name string) (repo.Role, error) {
	f.gotGetRoleByNameArg = name
	if f.getRoleByNameErr != nil {
		return repo.Role{}, f.getRoleByNameErr
	}
	return f.getRoleByNameResult, nil
}

func newCatalogTestServer(permissions *fakePermissionCatalogReader) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, nil, permissions, nil, nil)
}

func TestServer_ListPermissions_ReturnsServiceAndKey(t *testing.T) {
	// Arrange: the /iam/roles permission picker (web-console-design.md 8章)
	// groups the catalog by registering service, so the response must carry
	// both fields per entry, not just permission_key.
	permissions := &fakePermissionCatalogReader{entries: []rbac.CatalogEntry{
		{Service: "application", PermissionKey: "application.deploy", BitIndex: 0},
		{Service: "iam", PermissionKey: "user.get", BitIndex: 1},
	}}
	s := newCatalogTestServer(permissions)

	// Act
	resp, err := s.ListPermissions(connecttest.WithRequest(t, context.Background(), &iamv1.ListPermissionsRequest{}))

	// Assert
	if err != nil {
		t.Fatalf("ListPermissions: %v", err)
	}
	got := resp.GetPermissions()
	if len(got) != 2 {
		t.Fatalf("got %d permissions, want 2: %+v", len(got), got)
	}
	if got[0].GetService() != "application" || got[0].GetPermissionKey() != "application.deploy" {
		t.Fatalf("got[0] = %+v, want service=application permission_key=application.deploy", got[0])
	}
	if got[1].GetService() != "iam" || got[1].GetPermissionKey() != "user.get" {
		t.Fatalf("got[1] = %+v, want service=iam permission_key=user.get", got[1])
	}
}

func (f *fakeCatalogService) InvalidateOnEnablementChange(context.Context, string, string, string) error {
	return nil
}
