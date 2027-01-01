package authz_test

import (
	"context"
	"sort"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// TestService_resolveEffectiveFromPostgres_batchesRoleLookups proves an L2
// cache miss resolves every distinct role referenced by a project's
// RoleBindings in a single roles.GetByIDs call, not one roles.GetByID call
// per distinct RoleID (the N+1 pattern this fix replaces).
func TestService_resolveEffectiveFromPostgres_batchesRoleLookups(t *testing.T) {
	tests := []struct {
		name     string
		bindings []rbac.RoleBinding
		wantIDs  []string
	}{
		{
			name:     "zero bindings",
			bindings: nil,
			wantIDs:  nil,
		},
		{
			name: "all same role",
			bindings: []rbac.RoleBinding{
				{ProjectID: projectA, Principal: alice, RoleID: "role-x"},
				{ProjectID: projectA, Principal: teamX, RoleID: "role-x"},
			},
			wantIDs: []string{"role-x"},
		},
		{
			name: "multiple distinct roles",
			bindings: []rbac.RoleBinding{
				{ProjectID: projectA, Principal: alice, RoleID: "role-viewer"},
				{ProjectID: projectA, Principal: teamX, RoleID: "role-editor"},
			},
			wantIDs: []string{"role-editor", "role-viewer"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			ctx := context.Background()
			roles := &fakeRoles{byID: map[string]repo.Role{
				"role-x":      {ID: "role-x", Permissions: rbac.NewPermissionSet()},
				"role-viewer": {ID: "role-viewer", Permissions: rbac.NewPermissionSet()},
				"role-editor": {ID: "role-editor", Permissions: rbac.NewPermissionSet()},
			}}
			svc := authz.NewService(
				&fakeRoleBindings{byProject: map[string][]rbac.RoleBinding{projectA: tt.bindings}},
				&fakeGroups{},
				roles,
				&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
			)

			// Act
			if _, _, err := svc.ListEffectivePermissions(ctx, projectA, alice); err != nil {
				t.Fatalf("ListEffectivePermissions: %v", err)
			}

			// Assert
			if len(tt.wantIDs) == 0 {
				if len(roles.calls) != 0 {
					t.Fatalf("GetByIDs call count = %d, want 0 for zero bindings", len(roles.calls))
				}
				return
			}
			if len(roles.calls) != 1 {
				t.Fatalf("GetByIDs call count = %d, want 1", len(roles.calls))
			}
			got := append([]string(nil), roles.calls[0]...)
			sort.Strings(got)
			want := append([]string(nil), tt.wantIDs...)
			sort.Strings(want)
			if len(got) != len(want) {
				t.Fatalf("GetByIDs called with %v, want %v", got, want)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("GetByIDs called with %v, want %v", got, want)
				}
			}
		})
	}
}
