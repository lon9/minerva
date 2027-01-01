package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	relA    = "rel-aaaaaaaaaa"
	relB    = "rel-bbbbbbbbbb"
	buildID = "bld-aaaaaaaaaa"
)

const (
	testAudience   = "minerva-platform"
	testAppsDomain = "apps.example.com"
	// testWorkloadAuthAddress is the ForwardAuth base URL (ADR-0122).
	testWorkloadAuthAddress = "http://workload-auth.minerva.svc:8117"
)

var fixedNow = time.Unix(1_800_000_000, 0)

type captureEvents struct {
	mu     sync.Mutex
	events []platformevents.Event
}

func (c *captureEvents) Record(_ context.Context, e platformevents.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

type harness struct {
	t      *testing.T
	c      client.Client
	events *captureEvents
	now    time.Time
	flag   bool
	// retention overrides Config.ReleaseRetentionCount; zero keeps the default.
	retention int
	// workloadAuth is Config.WorkloadAuthAddress; newHarness sets it so IAM
	// (the default) Applications get their public route. A test clears it to
	// see the fail-closed behaviour.
	workloadAuth string
}

func newHarness(t *testing.T, flaggerEnabled bool, objs ...client.Object) *harness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	scheme.AddKnownTypeWithName(FlaggerCanaryGVK, &unstructured.Unstructured{})
	listGVK := FlaggerCanaryGVK
	listGVK.Kind += "List"
	scheme.AddKnownTypeWithName(listGVK, &unstructured.UnstructuredList{})
	scheme.AddKnownTypeWithName(TraefikIngressRouteGVK, &unstructured.Unstructured{})
	routeList := TraefikIngressRouteGVK
	routeList.Kind += "List"
	scheme.AddKnownTypeWithName(routeList, &unstructured.UnstructuredList{})
	scheme.AddKnownTypeWithName(TraefikMiddlewareGVK, &unstructured.Unstructured{})
	middlewareList := TraefikMiddlewareGVK
	middlewareList.Kind += "List"
	scheme.AddKnownTypeWithName(middlewareList, &unstructured.UnstructuredList{})
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Application{}, &paasv1beta1.Release{}, &appsv1.Deployment{}).Build()
	return &harness{t: t, c: c, events: &captureEvents{}, now: fixedNow, flag: flaggerEnabled, workloadAuth: testWorkloadAuthAddress}
}

func (h *harness) reconcile() reconcile.Result {
	h.t.Helper()
	r := &ApplicationReconciler{
		Client:        h.c,
		Config:        Config{FlaggerEnabled: h.flag, WorkloadIdentityAudience: testAudience, AppsBaseDomain: testAppsDomain, ReleaseRetentionCount: h.retention, WorkloadAuthAddress: h.workloadAuth},
		Notifications: h.events,
		Now:           func() time.Time { return h.now },
	}
	res, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testAppName})
	require.NoError(h.t, err)
	return res
}

func (h *harness) get(obj client.Object, name string) {
	h.t.Helper()
	require.NoError(h.t, h.c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: name}, obj))
}

func (h *harness) exists(obj client.Object, name string) bool {
	h.t.Helper()
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(h.t, err)
	return true
}

func (h *harness) release(name string) *paasv1beta1.Release {
	h.t.Helper()
	var r paasv1beta1.Release
	h.get(&r, name)
	return &r
}

func (h *harness) app() *paasv1beta1.Application {
	h.t.Helper()
	var a paasv1beta1.Application
	h.get(&a, testAppName)
	return &a
}

// markDeploymentReady plays the Deployment controller: all replicas updated and available.
func (h *harness) markDeploymentReady(name string) {
	h.t.Helper()
	var d appsv1.Deployment
	h.get(&d, name)
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	d.Status = appsv1.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: want, UpdatedReplicas: want, AvailableReplicas: want}
	require.NoError(h.t, h.c.Status().Update(context.Background(), &d))
}

func (h *harness) setCanaryPhase(phase string, weight int64) {
	h.t.Helper()
	c := canaryObject()
	h.get(c, testAppName)
	require.NoError(h.t, unstructured.SetNestedField(c.Object, phase, "status", "phase"))
	require.NoError(h.t, unstructured.SetNestedField(c.Object, weight, "status", "canaryWeight"))
	require.NoError(h.t, h.c.Update(context.Background(), c))
}

func canaryObject() *unstructured.Unstructured {
	c := &unstructured.Unstructured{}
	c.SetGroupVersionKind(FlaggerCanaryGVK)
	return c
}

func appWith(active string, mutate func(*paasv1beta1.Application)) *paasv1beta1.Application {
	a := testApp()
	a.Spec.ActiveReleaseRef = active
	if mutate != nil {
		mutate(a)
	}
	return a
}

func releaseNamed(name string, phase paasv1beta1.ReleasePhase, mutate func(*paasv1beta1.ReleaseSpec)) *paasv1beta1.Release {
	r := testRelease(mutate)
	r.Name = name
	r.Status.Phase = phase
	return r
}

func imageBuild() *paasv1beta1.Build {
	return &paasv1beta1.Build{
		Name: buildID, Namespace: testNS,
		Status: paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: testImage},
	}
}

func buildWithImage(name, image string) *paasv1beta1.Build {
	b := imageBuild()
	b.Name = name
	b.Status.ImageRef = image
	return b
}

func canaryStrategy(s *paasv1beta1.ReleaseSpec) {
	s.RolloutStrategy = paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 50}}}
}

func readyReason(conds []metav1.Condition) (string, metav1.ConditionStatus) {
	c := apimeta.FindStatusCondition(conds, paasv1beta1.ConditionReleaseReady)
	if c == nil {
		return "", ""
	}
	return c.Reason, c.Status
}

func TestApplicationReconciler_rollingUpdateFirstDeployCreatesWorkloadAndTracksTheRollout(t *testing.T) {
	// Arrange
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())

	// Act
	h.reconcile()

	// Assert: workload created from the Release and its Build's image
	var d appsv1.Deployment
	h.get(&d, testAppName)
	require.Equal(t, testImage, d.Spec.Template.Spec.Containers[0].Image)
	var svc corev1.Service
	h.get(&svc, testAppName)
	require.False(t, h.exists(canaryObject(), testAppName))
	require.False(t, h.exists(&autoscalingv2.HorizontalPodAutoscaler{}, testAppName))
	// Assert: rollout in progress until the Deployment reports ready
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonDeploying, reason)
	require.Empty(t, h.events.events)

	// Act: the Deployment becomes ready
	h.markDeploymentReady(testAppName)
	h.reconcile()

	// Assert: Active, current release recorded, one success notification
	rel = h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseActive, rel.Status.Phase)
	require.Equal(t, int32(100), rel.Status.TrafficPercentage)
	app := h.app()
	require.Equal(t, relA, app.Status.CurrentReleaseRef)
	require.Equal(t, int64(3), app.Status.ObservedGeneration)
	reason, status := readyReason(app.Status.Conditions)
	require.Equal(t, reasonRolloutSucceeded, reason)
	require.Equal(t, metav1.ConditionTrue, status)
	require.Len(t, h.events.events, 1)
	ev := h.events.events[0]
	require.Equal(t, "release.rollout_succeeded", ev.EventType)
	require.Equal(t, platformevents.ScopeProject, ev.Scope)
	require.Equal(t, "p1", ev.ProjectID)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.Payload), &payload))
	require.Equal(t, relA, payload["release_id"])
	require.Equal(t, testAppName, payload["application_id"])
	require.Equal(t, "e1", payload["environment_id"], "the Console links to the Application through its Environment")

	// Act: reconciling again changes nothing and does not notify twice
	h.reconcile()
	require.Len(t, h.events.events, 1)
}

func TestApplicationReconciler_newReleaseReplacesTheTemplateButKeepsReplicasAndSupersedesTheOldOne(t *testing.T) {
	// Arrange: A is live at 5 replicas (HPA-managed), the Application now points at B
	h := newHarness(t, false,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 9}
		}),
		releaseNamed(relA, "", nil), imageBuild(), buildWithImage("bld-bbbbbbbbbb", "registry.example.com/p1/web@sha256:new"),
		releaseNamed(relB, "", func(s *paasv1beta1.ReleaseSpec) { s.BuildRef = "bld-bbbbbbbbbb" }))
	h.reconcile()
	var d appsv1.Deployment
	h.get(&d, testAppName)
	d.Spec.Replicas = new(int32(5))
	require.NoError(t, h.c.Update(context.Background(), &d))
	h.markDeploymentReady(testAppName)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)

	// Act: promote B
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()

	// Assert: template switched, replicas untouched, A still serving, B rolling out
	h.get(&d, testAppName)
	require.Equal(t, "registry.example.com/p1/web@sha256:new", d.Spec.Template.Spec.Containers[0].Image)
	require.Equal(t, int32(5), *d.Spec.Replicas)
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relB).Status.Phase)

	// Act: B finishes
	h.markDeploymentReady(testAppName)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relB).Status.Phase)
	require.Equal(t, paasv1beta1.ReleasePhaseSuperseded, h.release(relA).Status.Phase)
	require.Equal(t, relB, h.app().Status.CurrentReleaseRef)
}

func TestApplicationReconciler_failedRolloutMarksTheReleaseFailedAndKeepsTheServingOne(t *testing.T) {
	// Arrange: A is Active and current; B is promoted but its Deployment never becomes available
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild(),
		releaseNamed(relB, "", nil))
	h.reconcile()
	h.markDeploymentReady(testAppName)
	h.reconcile()
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()
	h.events.events = nil

	// Act: the Deployment controller gives up
	var d appsv1.Deployment
	h.get(&d, testAppName)
	d.Status = appsv1.DeploymentStatus{ObservedGeneration: d.Generation, Replicas: 1, UpdatedReplicas: 1, Conditions: []appsv1.DeploymentCondition{{
		Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded", Message: "deadline",
	}}}
	require.NoError(t, h.c.Status().Update(context.Background(), &d))
	h.reconcile()

	// Assert
	relBObj := h.release(relB)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, relBObj.Status.Phase)
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	app = h.app()
	require.Equal(t, relA, app.Status.CurrentReleaseRef)
	reason, status := readyReason(app.Status.Conditions)
	require.Equal(t, reasonProgressDeadline, reason)
	require.Equal(t, metav1.ConditionFalse, status)
	require.NotNil(t, apimeta.FindStatusCondition(app.Status.Conditions, paasv1beta1.ConditionDegraded))
	require.Len(t, h.events.events, 1)
	require.Equal(t, "release.rollout_failed", h.events.events[0].EventType)
	require.Equal(t, platformevents.SeverityError, h.events.events[0].Severity)
}

func TestApplicationReconciler_scalingPolicyDrivesTheHPA(t *testing.T) {
	// Arrange
	h := newHarness(t, false,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 4}
		}),
		releaseNamed(relA, "", nil), imageBuild())

	// Act & Assert: created
	h.reconcile()
	var hpa autoscalingv2.HorizontalPodAutoscaler
	h.get(&hpa, testAppName)
	require.Equal(t, int32(4), hpa.Spec.MaxReplicas)

	// Act & Assert: updated
	app := h.app()
	app.Spec.Scaling.MaxReplicas = 8
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()
	h.get(&hpa, testAppName)
	require.Equal(t, int32(8), hpa.Spec.MaxReplicas)

	// Act & Assert: removed with the policy
	app = h.app()
	app.Spec.Scaling = nil
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()
	require.False(t, h.exists(&autoscalingv2.HorizontalPodAutoscaler{}, testAppName))
}

func TestApplicationReconciler_withoutActiveReleaseCreatesNothingAndSaysWhy(t *testing.T) {
	h := newHarness(t, false, appWith("", nil))

	h.reconcile()

	require.False(t, h.exists(&appsv1.Deployment{}, testAppName))
	reason, status := readyReason(h.app().Status.Conditions)
	require.Equal(t, reasonNoActiveRelease, reason)
	require.Equal(t, metav1.ConditionFalse, status)
}

func TestApplicationReconciler_reportsAMissingReleaseOrBuildImage(t *testing.T) {
	missingRelease := newHarness(t, false, appWith(relA, nil))
	missingRelease.reconcile()
	reason, _ := readyReason(missingRelease.app().Status.Conditions)
	require.Equal(t, reasonReleaseNotFound, reason)

	noImage := imageBuild()
	noImage.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseRunning}
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), noImage)
	h.reconcile()
	reason, _ = readyReason(h.app().Status.Conditions)
	require.Equal(t, reasonImageUnavailable, reason)
	require.False(t, h.exists(&appsv1.Deployment{}, testAppName), "nothing may be deployed without an image")
}

func TestApplicationReconciler_ignoresMissingApplications(t *testing.T) {
	h := newHarness(t, false)

	res := h.reconcile()

	require.Equal(t, reconcile.Result{}, res)
}

func TestApplicationReconciler_canaryReleaseIsRefusedWhenFlaggerIsNotEnabled(t *testing.T) {
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild())

	h.reconcile()

	require.False(t, h.exists(&appsv1.Deployment{}, testAppName))
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonCanaryUnavailable, reason)
}

func TestApplicationReconciler_canaryTargetsADeploymentWhosePodsCarryTheWorkloadKind(t *testing.T) {
	// Arrange: Flagger copies the target's pod template to the -primary Pods, so the label
	// metering's compute rules select by must be on that template.
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}
		}),
		releaseNamed(relA, "", canaryStrategy), imageBuild())

	// Act
	h.reconcile()

	// Assert
	canary := canaryObject()
	h.get(canary, testAppName)
	targetKind, _, _ := unstructuredString(canary, "spec", "targetRef", "kind")
	targetName, _, _ := unstructuredString(canary, "spec", "targetRef", "name")
	require.Equal(t, "Deployment", targetKind)
	var target appsv1.Deployment
	h.get(&target, targetName)
	require.Equal(t, paasv1beta1.WorkloadKindApplication, target.Spec.Template.Labels[paasv1beta1.LabelWorkloadKind])
	require.Equal(t, testAppName, target.Spec.Template.Labels[paasv1beta1.LabelWorkloadID])
}

func TestApplicationReconciler_canaryFirstDeployCreatesCanaryInsteadOfAService(t *testing.T) {
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}
		}),
		releaseNamed(relA, "", canaryStrategy), imageBuild())

	h.reconcile()

	canary := canaryObject()
	h.get(canary, testAppName)
	skip, _, _ := unstructuredBool(canary, "spec", "skipAnalysis")
	require.False(t, skip)
	require.False(t, h.exists(&corev1.Service{}, testAppName), "Flagger owns the Services of a Canary Application")
	h.get(&appsv1.Deployment{}, testAppName)
	h.get(&autoscalingv2.HorizontalPodAutoscaler{}, testAppName)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relA).Status.Phase)

	// Act: Flagger finishes initialising
	h.setCanaryPhase("Initialized", 0)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	require.Equal(t, relA, h.app().Status.CurrentReleaseRef)
	require.Len(t, h.events.events, 1)
}

func TestApplicationReconciler_canaryMapsProgressAndDistrustsAStaleTerminalPhase(t *testing.T) {
	// Arrange: A is live under a Canary that last reported Succeeded
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild(),
		releaseNamed(relB, "", canaryStrategy))
	h.reconcile()
	h.setCanaryPhase("Initialized", 0)
	h.reconcile()
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))
	h.events.events = nil

	// Act: switch to B while Flagger still says Initialized/Succeeded
	h.setCanaryPhase("Succeeded", 0)
	h.reconcile()

	// Assert: B is not reported Active yet
	relBObj := h.release(relB)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, relBObj.Status.Phase)
	reason, _ := readyReason(relBObj.Status.Conditions)
	require.Equal(t, reasonRolloutStarted, reason)
	require.Empty(t, h.events.events)

	// Act: Flagger notices and progresses
	h.setCanaryPhase("Progressing", 50)
	h.reconcile()
	relBObj = h.release(relB)
	require.Equal(t, int32(50), relBObj.Status.TrafficPercentage)
	reason, _ = readyReason(relBObj.Status.Conditions)
	require.Equal(t, reasonRollingOut, reason)
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	require.Equal(t, int32(50), h.release(relA).Status.TrafficPercentage)

	// Act: promotion completes
	h.setCanaryPhase("Succeeded", 0)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relB).Status.Phase)
	require.Equal(t, paasv1beta1.ReleasePhaseSuperseded, h.release(relA).Status.Phase)
	require.Equal(t, relB, h.app().Status.CurrentReleaseRef)
	require.Equal(t, int32(0), h.release(relA).Status.TrafficPercentage)
	require.Len(t, h.events.events, 1)
}

func TestApplicationReconciler_staleTerminalPhaseIsAcceptedOnceTheGracePeriodPasses(t *testing.T) {
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild(), releaseNamed(relB, "", canaryStrategy))
	h.reconcile()
	h.setCanaryPhase("Initialized", 0)
	h.reconcile()
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relB).Status.Phase)

	// Act: Flagger promoted so quickly no intermediate phase was ever observed
	h.now = h.now.Add(2 * canaryDetectionGrace)
	res := h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relB).Status.Phase)
	require.Zero(t, res.RequeueAfter)
}

func TestApplicationReconciler_holdingAStaleTerminalPhaseRequeuesForTheGraceDeadline(t *testing.T) {
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild(), releaseNamed(relB, "", canaryStrategy))
	h.reconcile()
	h.setCanaryPhase("Initialized", 0)
	h.reconcile()
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))

	res := h.reconcile()

	require.Positive(t, res.RequeueAfter)
	require.LessOrEqual(t, res.RequeueAfter, canaryDetectionGrace+time.Second)
}

func TestApplicationReconciler_rollbackSkipsAnalysisUntilTheReleaseIsActiveAgain(t *testing.T) {
	// Arrange: B is live, A was superseded; the Application is rolled back to A
	h := newHarness(t, true, appWith(relB, nil), releaseNamed(relA, "", canaryStrategy), imageBuild(),
		releaseNamed(relB, "", canaryStrategy))
	h.reconcile()
	h.setCanaryPhase("Initialized", 0)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relB).Status.Phase)
	relAObj := h.release(relA)
	relAObj.Status.Phase = paasv1beta1.ReleasePhaseSuperseded
	require.NoError(t, h.c.Status().Update(context.Background(), relAObj))
	app := h.app()
	app.Spec.ActiveReleaseRef = relA
	require.NoError(t, h.c.Update(context.Background(), app))

	// Act
	h.setCanaryPhase("Succeeded", 0)
	h.reconcile()

	// Assert: analysis is skipped for this rollback only
	canary := canaryObject()
	h.get(canary, testAppName)
	skip, _, _ := unstructuredBool(canary, "spec", "skipAnalysis")
	require.True(t, skip)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relA).Status.Phase)

	// Act: Flagger promotes and the rollback completes
	h.setCanaryPhase("Progressing", 50)
	h.reconcile()
	h.setCanaryPhase("Succeeded", 0)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	h.reconcile()

	// Assert: skipAnalysis is switched back off so the next release is analysed
	h.get(canary, testAppName)
	skip, _, _ = unstructuredBool(canary, "spec", "skipAnalysis")
	require.False(t, skip)
	require.Equal(t, paasv1beta1.ReleasePhaseSuperseded, h.release(relB).Status.Phase)
}

func TestApplicationReconciler_unknownAnalysisProfileFailsTheRelease(t *testing.T) {
	h := newHarness(t, true, appWith(relA, nil), imageBuild(), releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) {
		canaryStrategy(s)
		s.RolloutStrategy.Analysis = &paasv1beta1.RolloutAnalysis{Enabled: true, Profile: "custom"}
	}))

	h.reconcile()

	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonInvalidAnalysisProfile, reason)
}

func TestApplicationReconciler_rollingUpdateAfterACanaryIsRefusedRatherThanFightingFlagger(t *testing.T) {
	h := newHarness(t, true, appWith(relA, nil), releaseNamed(relA, "", canaryStrategy), imageBuild(), releaseNamed(relB, "", nil))
	h.reconcile()
	h.setCanaryPhase("Initialized", 0)
	h.reconcile()
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))

	h.reconcile()

	relBObj := h.release(relB)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, relBObj.Status.Phase)
	reason, _ := readyReason(relBObj.Status.Conditions)
	require.Equal(t, reasonStrategyChangeUnsupported, reason)
	var d appsv1.Deployment
	h.get(&d, testAppName)
	require.Equal(t, testImage, d.Spec.Template.Spec.Containers[0].Image)
}

func TestReleaseToApplicationRequest_mapsAReleaseToItsApplication(t *testing.T) {
	rel := releaseNamed(relA, "", nil)

	reqs := releaseToApplicationRequest(context.Background(), rel)

	require.Equal(t, []reconcile.Request{{Namespace: testNS, Name: testAppName}}, reqs)
	require.Empty(t, releaseToApplicationRequest(context.Background(), &corev1.Pod{}))
}

func TestApplicationReconciler_serviceFollowsThePortOfTheActiveRelease(t *testing.T) {
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild(),
		releaseNamed(relB, "", func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 9090 }))
	h.reconcile()
	h.markDeploymentReady(testAppName)
	h.reconcile()
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))

	h.reconcile()

	var svc corev1.Service
	h.get(&svc, testAppName)
	require.Equal(t, int32(9090), svc.Spec.Ports[0].Port)
}

func TestApplicationReconciler_rollbackToASupersededReleaseRedeploysItWithoutCanary(t *testing.T) {
	// Arrange: B is live, A was superseded
	h := newHarness(t, false, appWith(relB, nil), imageBuild(), releaseNamed(relB, "", nil),
		releaseNamed(relA, paasv1beta1.ReleasePhaseSuperseded, func(s *paasv1beta1.ReleaseSpec) { s.Container.Args = []string{"--old"} }))
	h.reconcile()
	h.markDeploymentReady(testAppName)
	h.reconcile()
	app := h.app()
	app.Spec.ActiveReleaseRef = relA
	require.NoError(t, h.c.Update(context.Background(), app))

	// Act
	h.reconcile()

	// Assert: A's pod template is written back and A is rolling out
	var d appsv1.Deployment
	h.get(&d, testAppName)
	require.Equal(t, []string{"--old"}, d.Spec.Template.Spec.Containers[0].Args)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, h.release(relA).Status.Phase)

	// Act: rollout completes
	h.markDeploymentReady(testAppName)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	require.Equal(t, paasv1beta1.ReleasePhaseSuperseded, h.release(relB).Status.Phase)
	require.Equal(t, relA, h.app().Status.CurrentReleaseRef)
}

// TestApplicationReconciler_objectsAreAcceptedByARealAPIServer runs the rolling
// update path against a real kube-apiserver (envtest), which validates the
// Deployment, Service and HPA the fake client would accept unchecked.
func TestApplicationReconciler_objectsAreAcceptedByARealAPIServer(t *testing.T) {
	c := startEnvtest(t)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{Name: testNS}))
	app := appWith("", func(a *paasv1beta1.Application) {
		a.UID, a.Generation, a.ResourceVersion = "", 0, ""
		// spec.name is required (and immutable) on a real API server; the fake
		// client used elsewhere does not enforce it.
		a.Spec.Name = "web"
		a.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}
		// PUBLIC so the rollout is not held back for want of workload-auth; this
		// envtest has no Traefik CRDs.
		a.Spec.Access = &paasv1beta1.ApplicationAccess{Auth: paasv1beta1.ApplicationAuthPublic}
	})
	require.NoError(t, c.Create(ctx, app))
	build := imageBuild()
	build.Spec = paasv1beta1.BuildSpec{
		Destination: paasv1beta1.BuildDestination{Repository: "web"},
		Source:      paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: testImage},
	}
	require.NoError(t, c.Create(ctx, build))
	build.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: testImage}
	require.NoError(t, c.Status().Update(ctx, build))
	rel := releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) {
		s.Container.ReadinessProbe = &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeHTTP, Path: "/healthz"}
		s.Container.Env = []paasv1beta1.EnvVar{{Name: "A", Value: "1"}}
	})
	require.NoError(t, c.Create(ctx, rel))
	app.Spec.ActiveReleaseRef = relA
	require.NoError(t, c.Update(ctx, app))

	r := &ApplicationReconciler{Client: c}
	_, err := r.Reconcile(ctx, reconcile.Request{Namespace: testNS, Name: testAppName})

	require.NoError(t, err)
	var d appsv1.Deployment
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: testAppName}, &d))
	require.Equal(t, "gvisor", *d.Spec.Template.Spec.RuntimeClassName)
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: testAppName}, &corev1.Service{}))
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: testAppName}, &autoscalingv2.HorizontalPodAutoscaler{}))
	var stored paasv1beta1.Release
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: relA}, &stored))
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, stored.Status.Phase)
	var storedApp paasv1beta1.Application
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: testNS, Name: testAppName}, &storedApp))
	require.NotEmpty(t, storedApp.Status.Conditions)
}

func TestApplicationReconciler_createsADedicatedTokenlessServiceAccountAndRecordsItInStatus(t *testing.T) {
	// Arrange
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())

	// Act
	h.reconcile()

	// Assert: one SA per Application, owned by it, no ambient token
	var sa corev1.ServiceAccount
	h.get(&sa, testAppName)
	require.False(t, *sa.AutomountServiceAccountToken)
	require.Equal(t, testAppName, sa.OwnerReferences[0].Name)
	require.Equal(t, testAppName, sa.Labels[paasv1beta1.LabelApplicationID])
	// Assert: the Pod runs as it and status names it
	var d appsv1.Deployment
	h.get(&d, testAppName)
	require.Equal(t, testAppName, d.Spec.Template.Spec.ServiceAccountName)
	require.Equal(t, testAppName, h.app().Status.ServiceAccountName)
}

func TestApplicationReconciler_recordsTheServiceAccountEvenWithoutAnActiveRelease(t *testing.T) {
	h := newHarness(t, false, appWith("", nil))

	h.reconcile()

	var sa corev1.ServiceAccount
	h.get(&sa, testAppName)
	require.Equal(t, testAppName, h.app().Status.ServiceAccountName)
}

func TestApplicationReconciler_serviceAccountCarriesNoImplicitRoleBinding(t *testing.T) {
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())

	h.reconcile()

	var rbs rbacv1.RoleBindingList
	require.NoError(t, h.c.List(context.Background(), &rbs))
	require.Empty(t, rbs.Items)
}

func TestApplicationReconciler_backfillsTheServiceAccountNameOnAnAlreadyReadyApplication(t *testing.T) {
	// Arrange: an Application reconciled before Workload Identity existed
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())
	h.reconcile()
	h.markDeploymentReady(testAppName)
	h.reconcile()
	app := h.app()
	app.Status.ServiceAccountName = ""
	require.NoError(t, h.c.Status().Update(context.Background(), app))

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, testAppName, h.app().Status.ServiceAccountName)
}

func TestBuildToApplicationRequests_wakesTheApplicationsOfReleasesUsingTheBuild(t *testing.T) {
	// Arrange
	h := newHarness(t, false, releaseNamed(relA, "", nil), releaseNamed(relB, "", func(s *paasv1beta1.ReleaseSpec) {
		s.BuildRef = "bld-other"
		s.ApplicationRef = "other-app"
	}))
	r := &ApplicationReconciler{Client: h.c}

	// Act
	reqs := r.buildToApplicationRequests(context.Background(), imageBuild())

	// Assert
	require.Equal(t, []reconcile.Request{{Namespace: testNS, Name: testAppName}}, reqs)
}

func TestBuildToApplicationRequests_ignoresBuildsWithoutAnImage(t *testing.T) {
	h := newHarness(t, false, releaseNamed(relA, "", nil))
	r := &ApplicationReconciler{Client: h.c}
	pending := imageBuild()
	pending.Status.ImageRef = ""

	require.Empty(t, r.buildToApplicationRequests(context.Background(), pending))
	require.Empty(t, r.buildToApplicationRequests(context.Background(), &corev1.Pod{}))
}

func TestApplicationReconciler_deploysTheConfigRevisionPinnedByTheRelease(t *testing.T) {
	cfg := testConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.Data = map[string]string{"LOG_LEVEL": "debug"}
		s.SecretName = "cfg-settings-3"
		s.SecretRefs = []paasv1beta1.SecretRef{{Name: "TOKEN", Secret: "token", Version: 1}}
	})
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) { s.ConfigRef = cfg.Name }), imageBuild(), cfg)

	h.reconcile()

	var d appsv1.Deployment
	h.get(&d, testAppName)
	c := d.Spec.Template.Spec.Containers[0]
	require.Equal(t, []corev1.EnvVar{{Name: "LOG_LEVEL", Value: "debug"}}, tenantEnv(c.Env))
	require.Equal(t, "cfg-settings-3", c.EnvFrom[0].SecretRef.Name)
}

func TestApplicationReconciler_failsTheReleaseWhenItsConfigRevisionIsMissing(t *testing.T) {
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) { s.ConfigRef = "settings-3" }), imageBuild())

	h.reconcile()

	require.False(t, h.exists(&appsv1.Deployment{}, testAppName), "nothing may be deployed without its config")
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonConfigNotFound, reason)
}

func TestApplicationReconciler_workerCreatesOnlyDeploymentServiceAccountAndHPA(t *testing.T) {
	// Arrange
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Kind = paasv1beta1.ApplicationKindWorker
			a.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}
		}),
		releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) {
			s.Container = paasv1beta1.ContainerSpec{Command: []string{"consume"}}
		}),
		imageBuild())

	// Act
	h.reconcile()

	// Assert: the workload exists, nothing that exposes it does
	var d appsv1.Deployment
	h.get(&d, testAppName)
	require.Empty(t, d.Spec.Template.Spec.Containers[0].Ports)
	var hpa autoscalingv2.HorizontalPodAutoscaler
	h.get(&hpa, testAppName)
	require.True(t, h.exists(&corev1.ServiceAccount{}, testAppName))
	require.False(t, h.exists(&corev1.Service{}, testAppName))
	require.False(t, h.exists(canaryObject(), testAppName))
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(TraefikIngressRouteGVK)
	require.False(t, h.exists(route, testAppName))

	// Act: the Deployment becomes ready
	h.markDeploymentReady(testAppName)
	h.reconcile()

	// Assert: Active, with no hostname
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	require.Empty(t, h.app().Status.Hostname)
}

func TestApplicationReconciler_workerWithACanaryReleaseFailsInsteadOfDeploying(t *testing.T) {
	// Arrange: CreateRelease refuses this, but a hand-written Release must not reach Flagger
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) { a.Spec.Kind = paasv1beta1.ApplicationKindWorker }),
		releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 0; canaryStrategy(s) }), imageBuild())

	// Act
	h.reconcile()

	// Assert
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonWorkerStrategyUnsupported, reason)
	require.False(t, h.exists(canaryObject(), testAppName))
	require.False(t, h.exists(&appsv1.Deployment{}, testAppName))
}

func TestApplicationReconciler_webReleaseWithoutAPortFailsInsteadOfLoopingOnAPIErrors(t *testing.T) {
	// Arrange: CreateRelease refuses this, but a hand-written Release must not wedge the reconciler
	h := newHarness(t, false, appWith(relA, nil),
		releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 0 }), imageBuild())

	// Act
	h.reconcile()

	// Assert
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonInvalidContainer, reason)
	require.False(t, h.exists(&appsv1.Deployment{}, testAppName))
}

func TestApplicationReconciler_workerReleaseWithoutAPortRemovesTheService(t *testing.T) {
	// Arrange: an earlier Release declared a port, so its Service exists
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Kind, a.Spec.Name = paasv1beta1.ApplicationKindWorker, "postgres"
		}),
		releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) { s.Container = paasv1beta1.ContainerSpec{Port: 5432} }),
		imageBuild())
	h.reconcile()
	require.True(t, h.exists(&corev1.Service{}, testAppName))
	require.True(t, h.exists(&corev1.Service{}, "postgres"))

	// Act: a Release without a port is promoted
	require.NoError(t, h.c.Create(context.Background(), releaseNamed(relB, "", func(s *paasv1beta1.ReleaseSpec) {
		s.Container = paasv1beta1.ContainerSpec{Command: []string{"consume"}}
	})))
	app := h.app()
	app.Spec.ActiveReleaseRef = relB
	require.NoError(t, h.c.Update(context.Background(), app))
	h.reconcile()

	// Assert
	require.False(t, h.exists(&corev1.Service{}, testAppName))
	require.False(t, h.exists(&corev1.Service{}, "postgres"), "the name alias goes with it")
}

func TestApplicationReconciler_workerWithAPortIsReachableByItsName(t *testing.T) {
	// Arrange
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Kind, a.Spec.Name = paasv1beta1.ApplicationKindWorker, "postgres"
		}),
		releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) { s.Container = paasv1beta1.ContainerSpec{Port: 5432} }),
		imageBuild())

	// Act
	h.reconcile()

	// Assert: an ExternalName Service of the Application's name points at the Service named by its id
	var alias corev1.Service
	h.get(&alias, "postgres")
	require.Equal(t, corev1.ServiceTypeExternalName, alias.Spec.Type)
	require.Equal(t, testAppName+"."+testNS+".svc.cluster.local", alias.Spec.ExternalName)
	require.True(t, metav1.IsControlledBy(&alias, h.app()))
}

func TestApplicationReconciler_aServiceOfThatNameWhichIsNotOursIsLeftAlone(t *testing.T) {
	// Arrange
	other := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "postgres", Namespace: testNS},
		Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}}}
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Kind, a.Spec.Name = paasv1beta1.ApplicationKindWorker, "postgres"
		}),
		releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) { s.Container = paasv1beta1.ContainerSpec{Port: 5432} }),
		imageBuild(), other)

	// Act
	h.reconcile()

	// Assert
	var got corev1.Service
	h.get(&got, "postgres")
	require.NotEqual(t, corev1.ServiceTypeExternalName, got.Spec.Type)
	require.Equal(t, int32(80), got.Spec.Ports[0].Port)
	require.True(t, h.exists(&corev1.Service{}, testAppName), "reachable by its id all the same")
}

func TestApplicationReconciler_workerReleaseWithAnUnusableProbeFails(t *testing.T) {
	cases := map[string]func(*paasv1beta1.ReleaseSpec){
		"tcp probe without a port": func(s *paasv1beta1.ReleaseSpec) {
			s.Container.ReadinessProbe = &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeTCP}
		},
		"http probe without a port": func(s *paasv1beta1.ReleaseSpec) {
			s.Container.LivenessProbe = &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeHTTP, Path: "/"}
		},
		"http probe with a port": func(s *paasv1beta1.ReleaseSpec) {
			s.Container.Port = 5432
			s.Container.LivenessProbe = &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeHTTP, Path: "/"}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, false,
				appWith(relA, func(a *paasv1beta1.Application) { a.Spec.Kind = paasv1beta1.ApplicationKindWorker }),
				releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 0; mutate(s) }), imageBuild())

			h.reconcile()

			rel := h.release(relA)
			require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
			reason, _ := readyReason(rel.Status.Conditions)
			require.Equal(t, reasonInvalidContainer, reason)
			require.False(t, h.exists(&appsv1.Deployment{}, testAppName))
		})
	}
}

func TestApplicationReconciler_workerWithAPortGetsOnlyAClusterIPService(t *testing.T) {
	// Arrange
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Kind, a.Spec.Name = paasv1beta1.ApplicationKindWorker, "postgres"
		}),
		releaseNamed(relA, "", func(s *paasv1beta1.ReleaseSpec) {
			s.Container = paasv1beta1.ContainerSpec{Port: 5432}
		}),
		imageBuild())

	// Act
	h.reconcile()

	// Assert: a Service, but no route, Canary or hostname
	var svc corev1.Service
	h.get(&svc, testAppName)
	require.Equal(t, int32(5432), svc.Spec.Ports[0].Port)
	require.False(t, h.exists(canaryObject(), testAppName))
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(TraefikIngressRouteGVK)
	require.False(t, h.exists(route, testAppName))
	h.markDeploymentReady(testAppName)
	h.reconcile()
	require.Equal(t, paasv1beta1.ReleasePhaseActive, h.release(relA).Status.Phase)
	require.Empty(t, h.app().Status.Hostname)
}

// A status write racing another writer fails with a Conflict that the next
// reconcile resolves, so it must be a quick requeue and not an error that
// controller-runtime logs at ERROR level on every occurrence.
func TestApplicationReconciler_statusConflictRequeuesInsteadOfFailing(t *testing.T) {
	// Arrange
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())
	conflicting := interceptor.NewClient(h.c.(client.WithWatch), interceptor.Funcs{
		SubResourceUpdate: func(_ context.Context, _ client.Client, _ string, obj client.Object, _ ...client.SubResourceUpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "releases"}, obj.GetName(), errors.New("the object has been modified"))
		},
	})
	r := &ApplicationReconciler{
		Client: conflicting,
		Config: Config{WorkloadIdentityAudience: testAudience, AppsBaseDomain: testAppsDomain},
		Now:    func() time.Time { return h.now },
	}

	// Act
	res, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testAppName})

	// Assert
	require.NoError(t, err)
	require.Positive(t, res.RequeueAfter)
}

func TestApplicationReconciler_aCanaryReleaseOfAnApplicationWithAVolumeFailsInsteadOfDeploying(t *testing.T) {
	// Arrange: a canary runs two Pods side by side, which a ReadWriteOnce volume cannot serve
	h := newHarness(t, true,
		appWith(relA, func(a *paasv1beta1.Application) {
			a.Spec.Volumes = []paasv1beta1.VolumeMount{{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/data"}}
		}),
		releaseNamed(relA, "", canaryStrategy), imageBuild())

	// Act
	h.reconcile()

	// Assert
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonVolumeStrategyUnsupported, reason)
	require.False(t, h.exists(canaryObject(), testAppName))
	require.False(t, h.exists(&appsv1.Deployment{}, testAppName))
}

// The Release's phase is persisted first, so a later write failing must not
// lose the notification: the retry sees the phase already reached (REL-009).
func TestApplicationReconciler_rolloutIsNotifiedOnceWhenALaterStatusWriteFails(t *testing.T) {
	// Arrange: a rolling out Release whose Deployment is ready, and an
	// Application status write that fails.
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())
	h.reconcile()
	h.markDeploymentReady(testAppName)
	failing := interceptor.NewClient(h.c.(client.WithWatch), interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			if _, ok := obj.(*paasv1beta1.Application); ok {
				return errors.New("apiserver unavailable")
			}
			return c.SubResource(sub).Update(ctx, obj, opts...)
		},
	})
	r := &ApplicationReconciler{
		Client:        failing,
		Config:        Config{WorkloadIdentityAudience: testAudience, AppsBaseDomain: testAppsDomain, WorkloadAuthAddress: h.workloadAuth},
		Notifications: h.events,
		Now:           func() time.Time { return h.now },
	}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testAppName})
	require.Error(t, err)

	// Act: the retry succeeds
	h.reconcile()

	// Assert
	require.Len(t, h.events.events, 1)
	require.Equal(t, "release.rollout_succeeded", h.events.events[0].EventType)
}
