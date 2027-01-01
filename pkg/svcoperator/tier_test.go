package svcoperator

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

func TestTierToProto(t *testing.T) {
	for _, tc := range []struct {
		in   rbac.Tier
		want serviceoperatorv1.PermissionTier
	}{
		{rbac.TierReader, serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER},
		{rbac.TierWriter, serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER},
		{rbac.TierAdmin, serviceoperatorv1.PermissionTier_PERMISSION_TIER_ADMIN},
	} {
		if got := TierToProto(tc.in); got != tc.want {
			t.Errorf("TierToProto(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
