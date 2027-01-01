package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func setCanaryStatus(h *harness, phase string, weight int64, moved time.Time) {
	h.t.Helper()
	c := canaryObject()
	h.get(c, testAppName)
	require.NoError(h.t, unstructured.SetNestedMap(c.Object, map[string]any{
		"phase": phase, "canaryWeight": weight, "lastTransitionTime": moved.UTC().Format(time.RFC3339),
	}, "status"))
	require.NoError(h.t, h.c.Update(context.Background(), c))
}

// ARCH-L16: a canary that nothing drives any more (Flagger down) must not stay
// rolling out for ever.
func TestApplicationReconciler_aCanaryThatStopsMovingFailsTheRelease(t *testing.T) {
	// Arrange: a canary at 20%
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild())
	h.reconcile()
	setCanaryStatus(h, "Progressing", 20, h.now)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relA).Status.Phase)

	// Act: it moved 29 minutes ago
	h.now = h.now.Add(29 * time.Minute)
	h.reconcile()

	// Assert: still within the limit
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relA).Status.Phase)

	// Act: 30 minutes without a move, then another reconcile
	h.now = h.now.Add(time.Minute)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	h.reconcile()

	// Assert: failed once, and it stays failed
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonRolloutStalled, reason)
	require.Len(t, h.events.events, 1)
	require.Equal(t, "release.rollout_failed", h.events.events[0].EventType)

	// Act: Flagger comes back and finishes
	setCanaryStatus(h, "Succeeded", 0, h.now)
	h.reconcile()

	// Assert: what the cluster now serves is reported
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
}

func TestApplicationReconciler_aCanaryThatKeepsMovingIsNotFailed(t *testing.T) {
	// Arrange
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild())
	h.reconcile()

	// Act: an hour of analysis, a step every 10 minutes
	for i := range 6 {
		h.now = h.now.Add(10 * time.Minute)
		setCanaryStatus(h, "Progressing", int64(10*(i+1)), h.now)
		h.reconcile()
	}

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relA).Status.Phase)
}

// The case the timeout exists for: Flagger is down when the next Release is
// promoted, so the Canary still reports the previous rollout's Succeeded.
func TestApplicationReconciler_aStaleSucceededCanaryNeverActivatesTheNextRelease(t *testing.T) {
	// Arrange: A is Active through a canary that Flagger finished
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild(),
		buildWithImage("bld-bbbbbbbbbb", "registry.example.com/p1/web@sha256:new"),
		releaseNamed(relB, "", func(s *paasv1beta1.ReleaseSpec) { canaryStrategy(s); s.BuildRef = "bld-bbbbbbbbbb" }))
	h.reconcile()
	setCanaryStatus(h, "Succeeded", 0, h.now)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	h.events.events = nil

	// Act: B is promoted an hour later and Flagger never reacts
	h.now = h.now.Add(time.Hour)
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()
	h.now = h.now.Add(2 * canaryDetectionGrace)
	h.reconcile()

	// Assert: still rolling out, not believed Active
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relB).Status.Phase)
	require.Empty(t, h.events.events)

	// Act: the limit passes, then another reconcile
	h.now = h.now.Add(30 * time.Minute)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, h.release(relB).Status.Phase)
	require.Len(t, h.events.events, 1)
	require.Equal(t, "release.rollout_failed", h.events.events[0].EventType)
}

func (h *harness) markDeploymentUnavailable(name string) {
	h.t.Helper()
	var d appsv1.Deployment
	h.get(&d, name)
	d.Status.AvailableReplicas, d.Status.ReadyReplicas = 0, 0
	require.NoError(h.t, h.c.Status().Update(context.Background(), &d))
}

// A Release that finished long ago whose primary restarts is not a stalled canary.
func TestApplicationReconciler_aPrimaryRestartLongAfterARolloutDoesNotFailTheRelease(t *testing.T) {
	// Arrange: A is Active
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild())
	h.reconcile()
	setCanaryStatus(h, "Succeeded", 0, h.now)
	h.addPrimary(1)
	h.markDeploymentReady(testAppName + "-primary")
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	h.events.events = nil

	// Act: an hour later the primary loses its Pods, then another reconcile
	h.now = h.now.Add(time.Hour)
	h.markDeploymentUnavailable(testAppName + "-primary")
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relA).Status.Phase)

	// Act: they come back
	h.markDeploymentReady(testAppName + "-primary")
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
}

func twoCanaryReleases(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild(),
		buildWithImage("bld-bbbbbbbbbb", "registry.example.com/p1/web@sha256:new"),
		releaseNamed(relB, "", func(s *paasv1beta1.ReleaseSpec) { canaryStrategy(s); s.BuildRef = "bld-bbbbbbbbbb" }))
	h.reconcile()
	setCanaryStatus(h, "Succeeded", 0, h.now)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	h.events.events = nil
	return h
}

func (h *harness) promote(release string) {
	h.t.Helper()
	app := h.app()
	app.Spec.ActiveReleaseRef = release
	require.NoError(h.t, h.c.Update(context.Background(), app))
}

// The template is written while suspended, so nothing changes it on resume.
func TestApplicationReconciler_aReleaseSwitchedWhileSuspendedDoesNotBelieveThePreviousResult(t *testing.T) {
	// Arrange
	h := twoCanaryReleases(t)
	h.setSuspended(true)
	h.reconcile()
	h.now = h.now.Add(time.Hour)
	h.promote(relB)
	h.reconcile()

	// Act: resume while Flagger is down
	h.setSuspended(false)
	h.reconcile()
	h.now = h.now.Add(2 * canaryDetectionGrace)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relB).Status.Phase)
	require.Equal(t, relA, h.app().Status.CurrentReleaseRef)
}

// The template was applied but the status write was lost.
func TestApplicationReconciler_aRetriedRolloutStartDoesNotBelieveThePreviousResult(t *testing.T) {
	// Arrange: B's template is applied, then its status is lost
	h := twoCanaryReleases(t)
	h.now = h.now.Add(time.Hour)
	h.promote(relB)
	h.reconcile()
	lost := h.release(relB)
	lost.Status = paasv1beta1.ReleaseStatus{}
	require.NoError(t, h.c.Status().Update(context.Background(), lost))

	// Act
	h.reconcile()
	h.now = h.now.Add(2 * canaryDetectionGrace)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relB).Status.Phase)
}

// A changing diagnosis must not restart the clock, and must survive the failure.
func TestApplicationReconciler_aChangingDiagnosisDoesNotPostponeTheStallAndIsKept(t *testing.T) {
	// Arrange: B rolls out and Flagger never reacts
	h := twoCanaryReleases(t)
	h.now = h.now.Add(time.Hour)
	h.promote(relB)
	h.reconcile()

	// Act: the Pod alternates between two failures for 30 minutes
	for i := range 6 {
		h.now = h.now.Add(5 * time.Minute)
		waiting := []string{"ImagePullBackOff", "ErrImagePull"}[i%2]
		pod := podWaiting(relB, waiting, "pull failed: "+waiting)
		pod.Name, pod.Namespace = "web-pod", testNS
		for k, v := range selectorLabels(h.app()) {
			pod.Labels[k] = v
		}
		_ = h.c.Delete(context.Background(), &pod)
		status := pod.Status
		require.NoError(t, h.c.Create(context.Background(), &pod))
		pod.Status = status
		require.NoError(t, h.c.Status().Update(context.Background(), &pod))
		h.reconcile()
	}

	// Assert
	rel := h.release(relB)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
	ready := apimeta.FindStatusCondition(rel.Status.Conditions, paasv1beta1.ConditionReleaseReady)
	require.Equal(t, reasonImagePullFailed, ready.Reason)
	require.Contains(t, ready.Message, "canary has not moved")
}

// Rolling back is the answer to a stalled canary. The Release rolled back to is
// still Active, so its clock starts now, not when it was first rolled out.
func TestApplicationReconciler_rollingBackAfterAStallDoesNotFailTheServingRelease(t *testing.T) {
	// Arrange: B stalls at 50% and fails; A keeps serving
	h := twoCanaryReleases(t)
	h.now = h.now.Add(time.Hour)
	h.promote(relB)
	h.reconcile()
	setCanaryStatus(h, "Progressing", 50, h.now)
	h.reconcile()
	h.now = h.now.Add(31 * time.Minute)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, h.release(relB).Status.Phase)
	h.events.events = nil

	// Act: roll back to A, twice
	h.promote(relA)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	h.reconcile()

	// Assert
	require.NotEqual(t, paasv1beta1.ReleasePhaseFailed, h.release(relA).Status.Phase)
	require.Empty(t, h.events.events)
}

// The same rollback after Flagger itself gave B up.
func TestApplicationReconciler_rollingBackDoesNotInheritTheFailedResult(t *testing.T) {
	// Arrange
	h := twoCanaryReleases(t)
	h.now = h.now.Add(time.Hour)
	h.promote(relB)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	setCanaryStatus(h, "Failed", 0, h.now)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, h.release(relB).Status.Phase)
	h.events.events = nil

	// Act: roll back to A before Flagger has noticed
	h.now = h.now.Add(time.Minute)
	h.promote(relA)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	h.reconcile()

	// Assert
	require.NotEqual(t, paasv1beta1.ReleasePhaseFailed, h.release(relA).Status.Phase)
	require.Empty(t, h.events.events)
}

func canarySkipsAnalysis(h *harness) bool {
	h.t.Helper()
	c := canaryObject()
	h.get(c, testAppName)
	skip, _, _ := unstructuredBool(c, "spec", "skipAnalysis")
	return skip
}

// Going back to the Release still served is a rollback: it must not be analysed
// again, and skipAnalysis must stay on until Flagger has run it.
func TestApplicationReconciler_rollingBackToTheServingReleaseSkipsAnalysisUntilFlaggerRanIt(t *testing.T) {
	// Arrange: B fails and A keeps serving
	h := twoCanaryReleases(t)
	h.now = h.now.Add(time.Hour)
	h.promote(relB)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	setCanaryStatus(h, "Failed", 0, h.now)
	h.reconcile()
	h.events.events = nil

	// Act: roll back to A; Flagger has not reacted yet
	h.promote(relA)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	h.reconcile()

	// Assert
	require.True(t, canarySkipsAnalysis(h))

	// Act: Flagger promotes it
	h.now = h.now.Add(time.Minute)
	setCanaryStatus(h, "Succeeded", 0, h.now)
	h.reconcile()
	h.reconcile()

	// Assert
	require.False(t, canarySkipsAnalysis(h))
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
}

func setCanaryRevisions(h *harness, applied, promoted string) {
	h.t.Helper()
	c := canaryObject()
	h.get(c, testAppName)
	require.NoError(h.t, unstructured.SetNestedField(c.Object, applied, "status", "lastAppliedSpec"))
	require.NoError(h.t, unstructured.SetNestedField(c.Object, promoted, "status", "lastPromotedSpec"))
	require.NoError(h.t, h.c.Update(context.Background(), c))
}

// Flagger starts nothing when the template returns to what its primary runs: it
// records the revision and stays Failed. That failure is not the serving
// Release's.
func TestApplicationReconciler_theFailedCanaryIsNotBlamedOnTheReleaseRolledBackTo(t *testing.T) {
	for name, after := range map[string]time.Duration{"later": time.Minute, "within the same second": 0} {
		t.Run(name, func(t *testing.T) { rollBackAfterAFailedCanary(t, after) })
	}
}

func rollBackAfterAFailedCanary(t *testing.T, after time.Duration) {
	t.Helper()
	// Arrange: B failed analysis, A keeps serving
	h := twoCanaryReleases(t)
	h.now = h.now.Add(time.Hour)
	h.promote(relB)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	setCanaryStatus(h, "Failed", 0, h.now)
	setCanaryRevisions(h, "hash-b", "hash-a")
	h.reconcile()

	// Act: roll back to A; Flagger has not reacted yet
	h.now = h.now.Add(after)
	h.promote(relA)
	h.reconcile()
	h.now = h.now.Add(time.Minute)
	h.reconcile()
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	require.True(t, canarySkipsAnalysis(h))

	// Act: Flagger records that the template is the primary's again
	h.now = h.now.Add(time.Minute)
	setCanaryStatus(h, "Failed", 0, h.now)
	setCanaryRevisions(h, "hash-a", "hash-a")
	h.reconcile()
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	require.False(t, canarySkipsAnalysis(h))
}
