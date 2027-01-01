package project

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/projectrepo"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func TestProjectStatus(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	requested := func(ago time.Duration) *time.Time { v := now.Add(-ago); return &v }
	cases := []struct {
		name       string
		p          projectrepo.Project
		failed     int
		wantPhase  commonv1.ResourcePhase
		wantReason string
	}{
		{"active", projectrepo.Project{State: projectrepo.StateActive}, -1, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active"},
		{"a Project its creator is still setting up is in progress", projectrepo.Project{State: projectrepo.StateActive, Provisioning: true}, -1, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Provisioning"},
		{"a requested deletion is restorable", projectrepo.Project{State: projectrepo.StateDeleteRequested, DeleteRequestedAt: requested(time.Hour)}, -1, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "DeleteRequested"},
		{"a cascade just after the grace period is simply deleting", projectrepo.Project{State: projectrepo.StateDeleting, DeleteRequestedAt: requested(DeletionGracePeriod + time.Hour)}, -1, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting"},
		{"a cascade stalled past the threshold awaits an operator", projectrepo.Project{State: projectrepo.StateDeleting, DeleteRequestedAt: requested(DeletionGracePeriod + DeletionStalledAfter + time.Minute)}, -1, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "AwaitingOperator"},
		{"a failed task awaits an operator at once", projectrepo.Project{State: projectrepo.StateDeleting, DeleteRequestedAt: requested(DeletionGracePeriod + time.Minute)}, 2, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "AwaitingOperator"},
		{"deleted", projectrepo.Project{State: projectrepo.StateDeleted}, -1, commonv1.ResourcePhase_RESOURCE_PHASE_DELETED, "Deleted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := projectStatus(tc.p, now, tc.failed)

			require.Equal(t, tc.wantPhase, got.GetPhase())
			require.Equal(t, tc.wantReason, got.GetReason())
		})
	}
}
