package orchestrator

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// aged returns a Release created `age` before fixedNow, so tests control the
// "created order" the retention policy sorts on.
func aged(name string, phase paasv1beta1.ReleasePhase, age time.Duration) *paasv1beta1.Release {
	r := releaseNamed(name, phase, nil)
	r.CreationTimestamp = metav1.NewTime(fixedNow.Add(-age))
	return r
}

func (h *harness) reconcileWithRetention(n int) {
	h.t.Helper()
	h.retention = n
	h.reconcile()
}

func releaseNames(t *testing.T, h *harness) []string {
	t.Helper()
	var list paasv1beta1.ReleaseList
	require.NoError(t, h.c.List(context.Background(), &list, client.InNamespace(testNS)))
	names := make([]string, 0, len(list.Items))
	for _, r := range list.Items {
		names = append(names, r.Name)
	}
	return names
}

func TestApplicationReconciler_retentionDeletesOldSupersededAndFailedReleasesBeyondTheLimit(t *testing.T) {
	// Arrange: retention 2, so only the two newest of the five survive besides the active one.
	h := newHarness(t, false, imageBuild(), appWith("rel-active", nil),
		aged("rel-active", paasv1beta1.ReleasePhaseActive, 10*time.Hour),
		aged("rel-old1", paasv1beta1.ReleasePhaseSuperseded, 5*time.Hour),
		aged("rel-old2", paasv1beta1.ReleasePhaseFailed, 4*time.Hour),
		aged("rel-new1", paasv1beta1.ReleasePhaseSuperseded, 2*time.Hour),
		aged("rel-new2", paasv1beta1.ReleasePhaseFailed, 1*time.Hour),
	)

	// Act
	h.reconcileWithRetention(2)

	// Assert
	require.ElementsMatch(t, []string{"rel-active", "rel-new1", "rel-new2"}, releaseNames(t, h))
}

func TestApplicationReconciler_retentionNeverDeletesTheRollbackTargetOrInFlightReleases(t *testing.T) {
	// Arrange: the oldest Release is what the Application currently runs
	// (status.currentReleaseRef) and another is still rolling out.
	app := appWith("rel-active", nil)
	app.Status.CurrentReleaseRef = "rel-current"
	h := newHarness(t, false, imageBuild(), app,
		aged("rel-active", paasv1beta1.ReleasePhaseActive, 1*time.Hour),
		aged("rel-current", paasv1beta1.ReleasePhaseSuperseded, 9*time.Hour),
		aged("rel-rolling", paasv1beta1.ReleasePhaseRollingOut, 8*time.Hour),
		aged("rel-pending", paasv1beta1.ReleasePhasePending, 7*time.Hour),
		aged("rel-gone", paasv1beta1.ReleasePhaseSuperseded, 6*time.Hour),
	)

	// Act
	h.reconcileWithRetention(1)

	// Assert
	require.ElementsMatch(t, []string{"rel-active", "rel-current", "rel-rolling", "rel-pending"}, releaseNames(t, h))
}

func TestApplicationReconciler_retentionOnlyTouchesTheApplicationsOwnReleases(t *testing.T) {
	// Arrange
	other := aged("rel-other-app", paasv1beta1.ReleasePhaseSuperseded, 20*time.Hour)
	other.Spec.ApplicationRef = "app-someone-else"
	h := newHarness(t, false, imageBuild(), appWith("rel-active", nil),
		aged("rel-active", paasv1beta1.ReleasePhaseActive, 1*time.Hour), other)

	// Act
	h.reconcileWithRetention(1)

	// Assert
	require.Contains(t, releaseNames(t, h), "rel-other-app")
}

func TestApplicationReconciler_retentionDefaultsToTenWhenUnset(t *testing.T) {
	// Arrange: 12 superseded Releases plus the active one.
	objs := []client.Object{imageBuild(), appWith("rel-active", nil), aged("rel-active", paasv1beta1.ReleasePhaseActive, 100*time.Hour)}
	for i := range 12 {
		objs = append(objs, aged(fmt.Sprintf("rel-s%02d", i), paasv1beta1.ReleasePhaseSuperseded, time.Duration(50-i)*time.Hour))
	}
	h := newHarness(t, false, objs...)

	// Act
	h.reconcile()

	// Assert: active + newest ten (s02..s11).
	require.Len(t, releaseNames(t, h), 11)
	require.NotContains(t, releaseNames(t, h), "rel-s00")
	require.NotContains(t, releaseNames(t, h), "rel-s01")
}

func TestApplicationReconciler_retentionAlsoRunsWhenNothingIsActive(t *testing.T) {
	// Arrange: an Application whose active Release was cleared still gets pruned.
	h := newHarness(t, false, imageBuild(), appWith("", nil),
		aged("rel-a", paasv1beta1.ReleasePhaseSuperseded, 3*time.Hour),
		aged("rel-b", paasv1beta1.ReleasePhaseSuperseded, 2*time.Hour),
		aged("rel-c", paasv1beta1.ReleasePhaseSuperseded, 1*time.Hour),
	)

	// Act
	h.reconcileWithRetention(1)

	// Assert
	require.Equal(t, []string{"rel-c"}, releaseNames(t, h))
}

func TestConfigValidate_rejectsNegativeReleaseRetentionCount(t *testing.T) {
	cfg := validConfig()
	cfg.ReleaseRetentionCount = -1

	require.ErrorContains(t, cfg.Validate(), "ReleaseRetentionCount")
}

func TestApplicationReconciler_listsAnApplicationsReleasesThroughTheFieldIndexWhenRegistered(t *testing.T) {
	// Arrange: the fake client rejects a MatchingFields list for a field with no index, so this
	// only passes when the lookup goes through ReleaseApplicationIndex.
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	mine := aged("rel-mine", paasv1beta1.ReleasePhaseActive, time.Hour)
	otherApp := aged("rel-other", paasv1beta1.ReleasePhaseActive, time.Hour)
	otherApp.Spec.ApplicationRef = "another-app"
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(mine, otherApp).
		WithIndex(&paasv1beta1.Release{}, ReleaseApplicationIndex, releaseApplicationIndexer).Build()
	r := &ApplicationReconciler{Client: c, ReleasesIndexed: true}
	app := appWith("rel-mine", nil)

	// Act
	got, err := r.releasesOf(context.Background(), app)

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "rel-mine", got[0].Name)
}

func TestApplicationReconciler_listsAnApplicationsReleasesByNamespaceScanWithoutTheIndex(t *testing.T) {
	// Arrange
	h := newHarness(t, false, appWith("rel-a", nil), aged("rel-a", paasv1beta1.ReleasePhaseActive, time.Hour))
	r := &ApplicationReconciler{Client: h.c}

	// Act
	got, err := r.releasesOf(context.Background(), appWith("rel-a", nil))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
}
