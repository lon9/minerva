package pubsub

import (
	"testing"

	"github.com/stretchr/testify/require"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func TestStatusToProto_mapsEveryStoredState(t *testing.T) {
	cases := []struct {
		name       string
		state      string
		failures   int
		wantPhase  commonv1.ResourcePhase
		wantReason string
	}{
		{"a fresh pending resource waits for the loop", "PENDING", 0, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Pending"},
		{"a pending resource the loop failed on says it is retrying", "PENDING", 3, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Retrying"},
		{"active is available", "ACTIVE", 0, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active"},
		{"deleting", "DELETING", 0, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting"},
		{"deleted", "DELETED", 0, commonv1.ResourcePhase_RESOURCE_PHASE_DELETED, "Deleted"},
		{"an unknown state is unspecified, never available", "BOGUS", 0, commonv1.ResourcePhase_RESOURCE_PHASE_UNSPECIFIED, "Unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := statusToProto(tc.state, tc.failures)

			require.Equal(t, tc.wantPhase, got.GetPhase())
			require.Equal(t, tc.wantReason, got.GetReason())
		})
	}
}

func TestStatusToProto_retryingMessageDoesNotLeakTheBackendError(t *testing.T) {
	got := statusToProto("PENDING", 2)

	require.Contains(t, got.GetMessage(), "2 failed attempts")
}
