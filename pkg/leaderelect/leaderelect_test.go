package leaderelect

import (
	"testing"

	"github.com/stretchr/testify/require"
	ctrl "sigs.k8s.io/controller-runtime"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestApply_leavesElectionOffByDefault(t *testing.T) {
	opts, err := Apply(ctrl.Options{}, envFrom(nil), "orchestrator.paas.dev")

	require.NoError(t, err)
	require.False(t, opts.LeaderElection)
	require.Empty(t, opts.LeaderElectionID)
}

func TestApply_enablesElectionWithIDAndNamespace(t *testing.T) {
	opts, err := Apply(ctrl.Options{}, envFrom(map[string]string{
		"LEADER_ELECT":  "true",
		"POD_NAMESPACE": "paas-system",
	}), "orchestrator.paas.dev")

	require.NoError(t, err)
	require.True(t, opts.LeaderElection)
	require.Equal(t, "orchestrator.paas.dev", opts.LeaderElectionID)
	require.Equal(t, "paas-system", opts.LeaderElectionNamespace)
	require.True(t, opts.LeaderElectionReleaseOnCancel, "a rolling update should hand over without waiting for the lease to expire")
}

func TestApply_keepsOtherOptions(t *testing.T) {
	in := ctrl.Options{HealthProbeBindAddress: ":8081"}

	opts, err := Apply(in, envFrom(map[string]string{"LEADER_ELECT": "1", "POD_NAMESPACE": "ns"}), "x")

	require.NoError(t, err)
	require.Equal(t, ":8081", opts.HealthProbeBindAddress)
	require.False(t, in.LeaderElection, "the input is not mutated")
}

func TestApply_rejectsElectionWithoutNamespace(t *testing.T) {
	_, err := Apply(ctrl.Options{}, envFrom(map[string]string{"LEADER_ELECT": "true"}), "x")

	require.ErrorContains(t, err, "POD_NAMESPACE")
}

func TestApply_rejectsUnparsableFlag(t *testing.T) {
	_, err := Apply(ctrl.Options{}, envFrom(map[string]string{"LEADER_ELECT": "maybe"}), "x")

	require.ErrorContains(t, err, "LEADER_ELECT")
}
