package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeBasicRoleRegistrar is an in-memory double for the subset of
// *admin.CatalogService admin.SeedIAMPermissions needs (ADR-0029:
// RegisterCatalog + GetRoleByName, replacing the old per-service
// RegisterPermission/RegisterBasicRole loop).
type fakeBasicRoleRegistrar struct {
	registerCatalogErr   error
	registerCatalogCalls []registerCatalogCall

	getRoleByNameErr    error
	getRoleByNameResult repo.Role
}

type registerCatalogCall struct {
	service         string
	specs           []rbac.PermissionSpec
	predefinedRoles []rbac.PredefinedRoleSpec
}

func (f *fakeBasicRoleRegistrar) RegisterCatalog(_ context.Context, service string, specs []rbac.PermissionSpec, predefinedRoles []rbac.PredefinedRoleSpec) error {
	f.registerCatalogCalls = append(f.registerCatalogCalls, registerCatalogCall{service: service, specs: specs, predefinedRoles: predefinedRoles})
	return f.registerCatalogErr
}

func (f *fakeBasicRoleRegistrar) GetRoleByName(_ context.Context, name string) (repo.Role, error) {
	if f.getRoleByNameErr != nil {
		return repo.Role{}, f.getRoleByNameErr
	}
	return f.getRoleByNameResult, nil
}

func TestSeedIAMPermissions_RegistersIAMsOwnCatalogAtAdminTier(t *testing.T) {
	// Arrange
	registrar := &fakeBasicRoleRegistrar{getRoleByNameResult: repo.Role{ID: "admin-role-1"}}

	// Act
	adminRole, err := admin.SeedIAMPermissions(connecttest.WithRequest(t, context.Background(), registrar))

	// Assert
	if err != nil {
		t.Fatalf("SeedIAMPermissions: %v", err)
	}
	if adminRole.ID != "admin-role-1" {
		t.Fatalf("SeedIAMPermissions returned admin role ID %q, want %q", adminRole.ID, "admin-role-1")
	}
	if len(registrar.registerCatalogCalls) != 1 {
		t.Fatalf("expected exactly one RegisterCatalog call, got %d", len(registrar.registerCatalogCalls))
	}
	call := registrar.registerCatalogCalls[0]
	if call.service != "iam" {
		t.Fatalf("expected service %q, got %q", "iam", call.service)
	}
	// +1 for PermissionIAMNotificationsReceive, the notification-only key
	// that rides along in PermissionSpecs but is deliberately excluded from
	// AllPermissionKeys (permissions.go's own doc comment).
	wantSpecs := len(admin.AllPermissionKeys) + 1
	if len(call.specs) != wantSpecs {
		t.Fatalf("expected %d specs, got %d", wantSpecs, len(call.specs))
	}
	for _, spec := range call.specs {
		if spec.Tier != rbac.TierAdmin {
			t.Fatalf("expected every IAM permission_key at tier=admin (IAM's own RPCs stay Admin-only), got %q at tier %v", spec.Key, spec.Tier)
		}
	}
}

func TestSeedIAMPermissions_RegistersIAMsOwnPredefinedRoles(t *testing.T) {
	// Arrange
	registrar := &fakeBasicRoleRegistrar{getRoleByNameResult: repo.Role{ID: "admin-role-1"}}

	// Act
	_, err := admin.SeedIAMPermissions(connecttest.WithRequest(t, context.Background(), registrar))

	// Assert
	if err != nil {
		t.Fatalf("SeedIAMPermissions: %v", err)
	}
	if len(registrar.registerCatalogCalls) != 1 {
		t.Fatalf("expected exactly one RegisterCatalog call, got %d", len(registrar.registerCatalogCalls))
	}
	got := registrar.registerCatalogCalls[0].predefinedRoles
	if len(got) != len(admin.PredefinedRoleSpecs) {
		t.Fatalf("RegisterCatalog got %d predefined roles, want %d (admin.PredefinedRoleSpecs)", len(got), len(admin.PredefinedRoleSpecs))
	}
	for i, role := range admin.PredefinedRoleSpecs {
		if got[i].Name != role.Name {
			t.Fatalf("predefinedRoles[%d].Name = %q, want %q", i, got[i].Name, role.Name)
		}
	}
}

func TestSeedIAMPermissions_PropagatesRegisterCatalogError(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unavailable")
	registrar := &fakeBasicRoleRegistrar{registerCatalogErr: wantErr}

	// Act
	_, err := admin.SeedIAMPermissions(connecttest.WithRequest(t, context.Background(), registrar))

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}

func TestSeedIAMPermissions_PropagatesGetRoleByNameError(t *testing.T) {
	// Arrange
	wantErr := errors.New("role not found (has migration 000015 run?)")
	registrar := &fakeBasicRoleRegistrar{getRoleByNameErr: wantErr}

	// Act
	_, err := admin.SeedIAMPermissions(connecttest.WithRequest(t, context.Background(), registrar))

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("got err %v, want %v", err, wantErr)
	}
}
