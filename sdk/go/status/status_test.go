package status

import (
	"testing"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func TestSettled_isTrueOnlyForTheFourSettledPhases(t *testing.T) {
	cases := map[commonv1.ResourcePhase]bool{
		commonv1.ResourcePhase_RESOURCE_PHASE_UNSPECIFIED: false,
		commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS: false,
		commonv1.ResourcePhase_RESOURCE_PHASE_DELETING:    false,
		commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE:   true,
		commonv1.ResourcePhase_RESOURCE_PHASE_FAILED:      true,
		commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED:     true,
		commonv1.ResourcePhase_RESOURCE_PHASE_DELETED:     true,
	}
	for phase, want := range cases {
		if got := Settled(&commonv1.ResourceStatus{Phase: phase}); got != want {
			t.Errorf("Settled(%s) = %v, want %v", phase, got, want)
		}
	}
}

func TestSettled_nilStatusIsNotSettled(t *testing.T) {
	if Settled(nil) {
		t.Fatal("a missing status must not count as settled")
	}
}

func TestSummary_omitsEmptyReasonAndMessage(t *testing.T) {
	got := Summary(&commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "ProgressDeadlineExceeded", Message: "deadline"})
	if want := "Failed: ProgressDeadlineExceeded - deadline"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if got := Summary(&commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}); got != "Available" {
		t.Fatalf("got %q", got)
	}
}

func TestBlocked_isTrueOnlyForAnInProgressResourceWaitingOnTheUser(t *testing.T) {
	cases := []struct {
		name string
		s    *commonv1.ResourceStatus
		want bool
	}{
		{"non-root image", &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "NonRootRequired"}, true},
		{"image pull failure", &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "ImagePullFailed"}, true},
		{"plain rollout", &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "RollingOut"}, false},
		{"quota may free up", &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "QuotaExceeded"}, false},
		{"already failed", &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "NonRootRequired"}, false},
		{"nil", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Blocked(c.s); got != c.want {
				t.Errorf("Blocked = %v, want %v", got, c.want)
			}
		})
	}
}
