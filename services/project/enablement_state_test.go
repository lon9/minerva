package project

import (
	"testing"
	"time"

	"github.com/lon9/minerva/db/projectrepo"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func TestEnabledServiceToProto_IsAvailableOnlyOnceTheNodeAgentCacheHasExpired(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	at := func(ago time.Duration) *time.Time { t := now.Add(-ago); return &t }
	for name, tc := range map[string]struct {
		propagatedAt *time.Time
		want         commonv1.ResourcePhase
	}{
		"not applied by IAM":      {want: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS},
		"applied just now":        {propagatedAt: at(time.Second), want: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS},
		"applied a cache TTL ago": {propagatedAt: at(5 * time.Second), want: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
	} {
		if got := enabledServiceToProto(projectrepo.ServiceEnablement{PropagatedAt: tc.propagatedAt}, now).GetStatus(); got.GetPhase() != tc.want {
			t.Errorf("%s: status = %v, want %v", name, got, tc.want)
		}
	}
}
