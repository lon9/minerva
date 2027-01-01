package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// liveHarness returns a harness whose Application runs relA. A RollingUpdate
// Application is driven to Active; a Canary one is left with Flagger's Canary
// reporting Succeeded.
func liveHarness(t *testing.T, flagger bool, mutateApp func(*paasv1beta1.Application), mutateRel func(*paasv1beta1.ReleaseSpec)) *harness {
	t.Helper()
	h := newHarness(t, flagger, appWith(relA, mutateApp), releaseNamed(relA, "", mutateRel), imageBuild())
	h.reconcile()
	if flagger {
		h.setCanaryPhase("Succeeded", 0)
	} else {
		h.markDeploymentReady(testAppName)
	}
	h.reconcile()
	return h
}

// addPrimary plays Flagger creating its primary Deployment.
func (h *harness) addPrimary(replicas int32) {
	h.t.Helper()
	labels := map[string]string{"x": "y"}
	require.NoError(h.t, h.c.Create(context.Background(), &appsv1.Deployment{
		Name: testAppName + "-primary", Namespace: testNS,
		Spec: appsv1.DeploymentSpec{
			Replicas: new(replicas),
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "i"}}},
			},
		},
	}))
}

func (h *harness) setSuspended(v bool) {
	h.t.Helper()
	app := h.app()
	app.Spec.Suspended = v
	require.NoError(h.t, h.c.Update(context.Background(), app))
}

func (h *harness) deployment(name string) *appsv1.Deployment {
	h.t.Helper()
	var d appsv1.Deployment
	h.get(&d, name)
	return &d
}

func scaledTo(minReplicas int32) func(*paasv1beta1.Application) {
	return func(a *paasv1beta1.Application) {
		a.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: minReplicas, MaxReplicas: 5}
	}
}

func TestApplicationReconciler_suspendScalesTheDeploymentToZeroAndKeepsTheRestOfTheWorkload(t *testing.T) {
	// Arrange: a live RollingUpdate Application with an HPA
	h := liveHarness(t, false, scaledTo(2), nil)
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)

	// Act
	h.setSuspended(true)
	h.reconcile()

	// Assert: no Pod, but Service, ServiceAccount and HPA stay
	require.Equal(t, int32(0), *h.deployment(testAppName).Spec.Replicas)
	require.True(t, h.exists(&corev1.Service{}, testAppName))
	require.True(t, h.exists(&corev1.ServiceAccount{}, testAppName))
	require.True(t, h.exists(&autoscalingv2.HorizontalPodAutoscaler{}, testAppName))
	// Assert: the Release goes back to Pending (ADR-0086) and the Application says why
	rel := h.release(relA)
	reason, status := readyReason(rel.Status.Conditions)
	require.Equal(t, paasv1beta1.ReleasePhasePending, rel.Status.Phase)
	require.Equal(t, reasonSuspended, reason)
	require.Equal(t, metav1.ConditionFalse, status)
	app := h.app()
	suspended := apimeta.FindStatusCondition(app.Status.Conditions, paasv1beta1.ConditionSuspended)
	require.NotNil(t, suspended)
	require.Equal(t, metav1.ConditionTrue, suspended.Status)
	require.Equal(t, int32(0), app.Status.ReadyReplicas)
	require.Equal(t, relA, app.Status.CurrentReleaseRef)
	// Assert: suspending is not a rollout outcome worth a notification
	require.Len(t, h.events.events, 1) // only the original deploy
}

func TestApplicationReconciler_suspendedReconcileIsStableAndDoesNotWriteAgain(t *testing.T) {
	// Arrange
	h := liveHarness(t, false, nil, nil)
	h.setSuspended(true)
	h.reconcile()
	before := h.deployment(testAppName).ResourceVersion

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, before, h.deployment(testAppName).ResourceVersion)
	require.Equal(t, int32(0), *h.deployment(testAppName).Spec.Replicas)
}

func TestApplicationReconciler_releaseSwitchWhileSuspendedUpdatesTheTemplateWithoutStartingPods(t *testing.T) {
	// Arrange
	h := liveHarness(t, false, nil, nil)
	require.NoError(t, h.c.Create(context.Background(), buildWithImage("bld-bbbbbbbbbb", "registry.example.com/p1/web@sha256:new")))
	require.NoError(t, h.c.Create(context.Background(), releaseNamed(relB, "", func(s *paasv1beta1.ReleaseSpec) { s.BuildRef = "bld-bbbbbbbbbb" })))
	h.setSuspended(true)
	h.reconcile()

	// Act: promote (or roll back to) B while suspended
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()

	// Assert: the pod template follows B, replicas stay 0, B stays Pending
	d := h.deployment(testAppName)
	require.Equal(t, "registry.example.com/p1/web@sha256:new", d.Spec.Template.Spec.Containers[0].Image)
	require.Equal(t, int32(0), *d.Spec.Replicas)
	require.Equal(t, paasv1beta1.ReleasePhasePending, h.release(relB).Status.Phase)
}

func TestApplicationReconciler_resumeRestoresTheMinimumReplicasAndReturnsToActive(t *testing.T) {
	// Arrange
	h := liveHarness(t, false, scaledTo(2), nil)
	h.setSuspended(true)
	h.reconcile()

	// Act
	h.setSuspended(false)
	h.reconcile()

	// Assert: Pods are back at the scaling minimum and the Release is rolling out again
	require.Equal(t, int32(2), *h.deployment(testAppName).Spec.Replicas)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relA).Status.Phase)
	require.Nil(t, apimeta.FindStatusCondition(h.app().Status.Conditions, paasv1beta1.ConditionSuspended))

	// Act: the Pods become ready
	h.markDeploymentReady(testAppName)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
}

func TestApplicationReconciler_resumeWithoutAScalingPolicyRestoresOneReplica(t *testing.T) {
	// Arrange
	h := liveHarness(t, false, nil, nil)
	h.setSuspended(true)
	h.reconcile()

	// Act
	h.setSuspended(false)
	h.reconcile()

	// Assert
	require.Equal(t, int32(1), *h.deployment(testAppName).Spec.Replicas)
}

func TestApplicationReconciler_canarySuspendPausesFlaggerBeforeZeroingBothDeployments(t *testing.T) {
	// Arrange: a live Canary Application; Flagger owns a 3-replica primary
	h := liveHarness(t, true, nil, canaryStrategy)
	h.addPrimary(3)

	// Act
	h.setSuspended(true)
	h.reconcile()

	// Assert: Canary suspended (so Flagger will not scale the primary back), everything at 0
	c := canaryObject()
	h.get(c, testAppName)
	suspend, found, _ := unstructured.NestedBool(c.Object, "spec", "suspend")
	require.True(t, found)
	require.True(t, suspend)
	require.Equal(t, int32(0), *h.deployment(testAppName + "-primary").Spec.Replicas)
	require.Equal(t, int32(0), *h.deployment(testAppName).Spec.Replicas)
	require.Equal(t, paasv1beta1.ReleasePhasePending, h.release(relA).Status.Phase)
}

func TestApplicationReconciler_canaryResumeRestoresThePrimaryAndSkipsAnalysis(t *testing.T) {
	// Arrange: suspended Canary Application with a zeroed primary
	h := liveHarness(t, true, scaledTo(2), canaryStrategy)
	h.addPrimary(4)
	h.setSuspended(true)
	h.reconcile()

	// Act
	h.setSuspended(false)
	h.reconcile()

	// Assert: primary back at the scaling minimum, Canary running again without a canary analysis
	require.Equal(t, int32(2), *h.deployment(testAppName + "-primary").Spec.Replicas)
	c := canaryObject()
	h.get(c, testAppName)
	_, found, _ := unstructured.NestedBool(c.Object, "spec", "suspend")
	require.False(t, found)
	skip, _, _ := unstructured.NestedBool(c.Object, "spec", "skipAnalysis")
	require.True(t, skip)
	require.Equal(t, relA, c.GetAnnotations()[annotationSkipAnalysisRelease])
}

func TestApplicationReconciler_canaryResumeBecomesActiveAsSoonAsThePrimaryIsReadyWithoutWaitingForFlagger(t *testing.T) {
	// Arrange: a suspended Canary Application; Flagger still reports its last Succeeded
	h := liveHarness(t, true, scaledTo(2), canaryStrategy)
	h.addPrimary(2)
	h.setSuspended(true)
	h.reconcile()

	// Act: resume - the template is unchanged, so Flagger starts no rollout
	h.setSuspended(false)
	res := h.reconcile()

	// Assert: not Active before any Pod is ready, and no 90s detection grace period is imposed
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.NotEqual(t, reasonRolloutStarted, reason)
	// The primary belongs to Flagger, so nothing wakes the Application when its Pods turn ready: poll.
	require.Equal(t, primaryReadyPoll, res.RequeueAfter)

	// Act: the primary's Pods become ready (no clock advance)
	h.markDeploymentReady(testAppName + "-primary")
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
}
