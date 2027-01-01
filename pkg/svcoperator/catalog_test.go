package svcoperator_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func trustedHeader() http.Header {
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "sa-1")
	h.Set(forwardauth.HeaderPrincipalType, "service_account")
	h.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return h
}

func tenantHeader() http.Header {
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "u-1")
	h.Set(forwardauth.HeaderPrincipalType, "user")
	return h
}

func TestDescribeCatalog_ReturnsPermissionsRolesAndLifecycle(t *testing.T) {
	// Arrange
	perms := []rbac.PermissionSpec{{Key: "a.read", Tier: rbac.TierReader}, {Key: "a.write", Tier: rbac.TierWriter}, {Key: "a.admin", Tier: rbac.TierAdmin}}
	roles := []rbac.PredefinedRoleSpec{{Name: "r", PermissionKeys: []string{"a.read"}}}
	life := &serviceoperatorv1.ServiceLifecycleSpec{Description: "d"}

	// Act
	resp, err := svcoperator.DescribeCatalog(connecttest.Context(t, trustedHeader()), perms, roles, life)

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	got := resp
	if len(got.Permissions) != 3 || got.Permissions[0].Tier != serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER ||
		got.Permissions[1].Tier != serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER ||
		got.Permissions[2].Tier != serviceoperatorv1.PermissionTier_PERMISSION_TIER_ADMIN {
		t.Errorf("permissions = %v", got.Permissions)
	}
	if len(got.PredefinedRoles) != 1 || got.PredefinedRoles[0].Name != "r" || got.Lifecycle != life {
		t.Errorf("roles/lifecycle = %v / %v", got.PredefinedRoles, got.Lifecycle)
	}
}

func TestDescribeCatalog_RejectsTenantCaller(t *testing.T) {
	// Act
	_, err := svcoperator.DescribeCatalog(connecttest.Context(t, tenantHeader()), nil, nil, nil)

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("code = %v, want PermissionDenied (err %v)", connect.CodeOf(err), err)
	}
}

func TestOnProjectServiceEnabled_GrantsForTrustedServiceOnly(t *testing.T) {
	// Arrange
	granter := &fakeGranter{}

	// Act
	denied := svcoperator.OnProjectServiceEnabled(context.Background(), tenantHeader(), granter, "build", "proj-1", "role-a")
	err := svcoperator.OnProjectServiceEnabled(context.Background(), trustedHeader(), granter, "build", "proj-1", "role-a")

	// Assert
	if connect.CodeOf(denied) != connect.CodePermissionDenied {
		t.Errorf("tenant code = %v, want PermissionDenied", connect.CodeOf(denied))
	}
	if err != nil || len(granter.gotRoles) != 1 || granter.gotRoles[0] != "role-a" {
		t.Errorf("err = %v, granted %v, want only the trusted call to grant role-a", err, granter.gotRoles)
	}
}
