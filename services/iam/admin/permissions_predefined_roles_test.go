package admin_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

func TestPredefinedRoleSpecs_NamesAreUnique(t *testing.T) {
	// Arrange
	seen := make(map[string]bool, len(admin.PredefinedRoleSpecs))

	// Act & Assert
	for _, role := range admin.PredefinedRoleSpecs {
		if role.Name == "" {
			t.Fatalf("PredefinedRoleSpecs contains a role with an empty Name")
		}
		if seen[role.Name] {
			t.Fatalf("PredefinedRoleSpecs contains duplicate name %q", role.Name)
		}
		seen[role.Name] = true
	}
}

func TestPredefinedRoleSpecs_EveryPermissionKeyIsARegisteredIAMKey(t *testing.T) {
	// Arrange: a predefined role referencing a permission_key IAM never
	// registers would fail at RegisterCatalog time (resolvePermissionSet
	// rejects unknown keys) - this guards that gap at the declaration site.
	known := make(map[string]bool, len(admin.AllPermissionKeys))
	for _, key := range admin.AllPermissionKeys {
		known[key] = true
	}

	// Act & Assert
	for _, role := range admin.PredefinedRoleSpecs {
		if len(role.PermissionKeys) == 0 {
			t.Fatalf("predefined role %q has no permission_keys", role.Name)
		}
		for _, key := range role.PermissionKeys {
			if !known[key] {
				t.Fatalf("predefined role %q references unknown permission_key %q", role.Name, key)
			}
		}
	}
}

func TestPredefinedRoleSpecs_SecurityReviewerIsReadOnly(t *testing.T) {
	// Arrange: iam.security.reviewer is meant to mirror GCP's
	// roles/iam.securityReviewer - view-only across every IAM resource, no
	// mutating permission_key.
	const roleName = "iam.security.reviewer"
	var role *rbac.PredefinedRoleSpec
	for i := range admin.PredefinedRoleSpecs {
		if admin.PredefinedRoleSpecs[i].Name == roleName {
			role = &admin.PredefinedRoleSpecs[i]
			break
		}
	}
	if role == nil {
		t.Fatalf("expected a predefined role named %q", roleName)
	}

	// Act & Assert
	for _, key := range role.PermissionKeys {
		if key != admin.PermissionRoleBindingRead && key != admin.PermissionGroupRead &&
			key != admin.PermissionRoleRead && key != admin.PermissionServiceAccountRead &&
			key != admin.PermissionWorkloadIdentityBindingRead {
			t.Fatalf("%q contains non-read permission_key %q", roleName, key)
		}
	}
}
