package admin_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin"
)

func TestPermissionSpecs_IncludesNotificationsReceiveKeyAtAdminTier(t *testing.T) {
	// Arrange: notification-service-design.md 4.2節's notification-only key
	// pattern (mirrors project.PermissionProjectNotificationsReceive), but at
	// tier=admin rather than tier=reader - IAM's new PROJECT-scoped events
	// (access_request.created, service_account.key_rotated/deleted) should
	// only reach Owner/Admin-tier role holders, not every project viewer
	// (2026-09-24 decision).
	want := rbac.PermissionSpec{Key: admin.PermissionIAMNotificationsReceive, Tier: rbac.TierAdmin}

	// Act & Assert
	for _, spec := range admin.PermissionSpecs {
		if spec.Key == want.Key {
			if spec != want {
				t.Fatalf("PermissionSpecs entry for %q = %+v, want %+v", want.Key, spec, want)
			}
			return
		}
	}
	t.Fatalf("PermissionSpecs is missing %q", want.Key)
}

func TestPermissionIAMNotificationsReceive_IsNotAnRPCPermissionKey(t *testing.T) {
	// Arrange: guards the classification above - if a future change starts
	// checking this key via requirePermission, it belongs in
	// AllPermissionKeys instead, and this test should be removed along with
	// that change.
	for _, key := range admin.AllPermissionKeys {
		if key == admin.PermissionIAMNotificationsReceive {
			t.Fatalf("AllPermissionKeys unexpectedly contains %q", admin.PermissionIAMNotificationsReceive)
		}
	}
}
