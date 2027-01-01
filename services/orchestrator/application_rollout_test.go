package orchestrator

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func canaryWithStatus(phase string, weight int64, conditionMessage string) *unstructured.Unstructured {
	status := map[string]any{"phase": phase, "canaryWeight": weight}
	if conditionMessage != "" {
		status["conditions"] = []any{map[string]any{"type": "Promoted", "status": "False", "reason": "Failed", "message": conditionMessage}}
	}
	c := &unstructured.Unstructured{Object: map[string]any{"status": status}}
	c.SetGroupVersionKind(FlaggerCanaryGVK)
	return c
}

func TestObserveCanary_mapsFlaggerPhasesToReleasePhaseAndTraffic(t *testing.T) {
	cases := []struct {
		phase   string
		weight  int64
		want    paasv1beta1.ReleasePhase
		traffic int32
	}{
		{"Initializing", 0, paasv1beta1.ReleasePhaseRollingOut, 0},
		{"Initialized", 0, paasv1beta1.ReleasePhaseActive, 100},
		{"Waiting", 0, paasv1beta1.ReleasePhaseRollingOut, 0},
		{"Progressing", 25, paasv1beta1.ReleasePhaseRollingOut, 25},
		{"Promoting", 50, paasv1beta1.ReleasePhaseRollingOut, 50},
		{"Finalising", 0, paasv1beta1.ReleasePhaseRollingOut, 100},
		{"Succeeded", 0, paasv1beta1.ReleasePhaseActive, 100},
		{"Failed", 25, paasv1beta1.ReleasePhaseFailed, 0},
	}
	for _, tc := range cases {
		t.Run(tc.phase, func(t *testing.T) {
			obs, ok := observeCanary(canaryWithStatus(tc.phase, tc.weight, ""))

			require.True(t, ok)
			require.Equal(t, tc.want, obs.Phase)
			require.Equal(t, tc.traffic, obs.Traffic)
		})
	}
}

func TestObserveCanary_failedCarriesFlaggersMessage(t *testing.T) {
	obs, ok := observeCanary(canaryWithStatus("Failed", 0, "Canary failed! No values found for metric request-success-rate"))

	require.True(t, ok)
	require.Equal(t, reasonAnalysisFailed, obs.Reason)
	require.Contains(t, obs.Message, "No values found")
}

func TestObserveCanary_ignoresPhasesItCannotMap(t *testing.T) {
	for _, phase := range []string{"", "Terminating", "Terminated", "Bogus"} {
		_, ok := observeCanary(canaryWithStatus(phase, 0, ""))
		require.False(t, ok, phase)
	}
}

func deployment(generation, observed int64, replicas, updated, available int32, conds ...appsv1.DeploymentCondition) *appsv1.Deployment {
	return &appsv1.Deployment{
		Generation: generation,
		Spec:       appsv1.DeploymentSpec{Replicas: new(replicas)},
		Status: appsv1.DeploymentStatus{
			ObservedGeneration: observed, Replicas: replicas, UpdatedReplicas: updated, AvailableReplicas: available, Conditions: conds,
		},
	}
}

func TestObserveDeployment_activeWhenEveryReplicaIsUpdatedAndAvailable(t *testing.T) {
	obs := observeDeployment(deployment(2, 2, 3, 3, 3))

	require.Equal(t, paasv1beta1.ReleasePhaseActive, obs.Phase)
	require.Equal(t, int32(100), obs.Traffic)
}

func TestObserveDeployment_rollingOutReportsTheUpdatedShare(t *testing.T) {
	obs := observeDeployment(deployment(2, 2, 4, 1, 3))

	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, obs.Phase)
	require.Equal(t, int32(25), obs.Traffic)
}

func TestObserveDeployment_staleObservedGenerationIsStillRollingOut(t *testing.T) {
	obs := observeDeployment(deployment(3, 2, 2, 2, 2))

	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, obs.Phase)
	require.Equal(t, int32(0), obs.Traffic)
}

func TestObserveDeployment_progressDeadlineExceededFails(t *testing.T) {
	obs := observeDeployment(deployment(2, 2, 2, 1, 0, appsv1.DeploymentCondition{
		Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded", Message: "took too long",
	}))

	require.Equal(t, paasv1beta1.ReleasePhaseFailed, obs.Phase)
	require.Equal(t, reasonProgressDeadline, obs.Reason)
	require.Equal(t, "took too long", obs.Message)
}

func TestObserveDeployment_nilReplicasMeansOne(t *testing.T) {
	d := deployment(1, 1, 1, 1, 1)
	d.Spec.Replicas = nil

	require.Equal(t, paasv1beta1.ReleasePhaseActive, observeDeployment(d).Phase)
}

func TestGuardStaleCanary_holdsATerminalPhaseUntilFlaggerHasNoticedTheChange(t *testing.T) {
	now := time.Unix(10_000, 0)
	started := new(metav1.NewTime(now.Add(-10 * time.Second)))
	stale := rolloutObservation{Phase: paasv1beta1.ReleasePhaseActive, Traffic: 100}

	got := guardStaleCanary(started, reasonRolloutStarted, time.Time{}, stale, now)

	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, got.Phase)
	require.Equal(t, int32(0), got.Traffic)
}

func TestGuardStaleCanary_acceptsTheTerminalPhaseAfterTheGracePeriod(t *testing.T) {
	now := time.Unix(10_000, 0)
	started := new(metav1.NewTime(now.Add(-2 * canaryDetectionGrace)))
	done := rolloutObservation{Phase: paasv1beta1.ReleasePhaseFailed}

	require.Equal(t, done, guardStaleCanary(started, reasonRolloutStarted, time.Time{}, done, now))
}

func TestGuardStaleCanary_passesThroughWhenNoStaleRiskExists(t *testing.T) {
	now := time.Unix(10_000, 0)
	done := rolloutObservation{Phase: paasv1beta1.ReleasePhaseActive, Traffic: 100}
	started := new(metav1.NewTime(now))

	require.Equal(t, done, guardStaleCanary(nil, reasonRolloutStarted, time.Time{}, done, now))
	require.Equal(t, done, guardStaleCanary(started, reasonDeploying, now, done, now))
	progressing := rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Traffic: 25}
	require.Equal(t, progressing, guardStaleCanary(started, reasonRolloutStarted, time.Time{}, progressing, now))
}
