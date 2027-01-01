package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

type kvHarness struct {
	t      *testing.T
	c      client.Client
	events *captureEvents
}

func newKVHarness(t *testing.T, kv *paasv1beta1.KVStore) *kvHarness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(kv).
		WithStatusSubresource(&paasv1beta1.KVStore{}, &appsv1.Deployment{}).Build()
	return &kvHarness{t: t, c: c, events: &captureEvents{}}
}

func (h *kvHarness) reconcile() reconcile.Result {
	h.t.Helper()
	r := &KVStoreReconciler{Client: h.c, Notifications: h.events}
	res, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: kvKey()})
	require.NoError(h.t, err)
	return res
}

func kvKey() types.NamespacedName {
	return types.NamespacedName{Namespace: "env-e1", Name: "kv-abcdefghij"}
}

func (h *kvHarness) store() *paasv1beta1.KVStore {
	h.t.Helper()
	var kv paasv1beta1.KVStore
	require.NoError(h.t, h.c.Get(context.Background(), kvKey(), &kv))
	return &kv
}

func (h *kvHarness) deployment() *appsv1.Deployment {
	h.t.Helper()
	var d appsv1.Deployment
	require.NoError(h.t, h.c.Get(context.Background(), kvKey(), &d))
	return &d
}

// podsReport is what the Deployment controller would write once the Pod is up.
func (h *kvHarness) podsReport(replicas, ready int32) {
	h.t.Helper()
	d := h.deployment()
	d.Status = appsv1.DeploymentStatus{
		ObservedGeneration: d.Generation, Replicas: replicas, UpdatedReplicas: replicas, ReadyReplicas: ready, AvailableReplicas: ready,
	}
	require.NoError(h.t, h.c.Status().Update(context.Background(), d))
}

// podTerminating reports that the Deployment has no live Pod but one is still shutting down.
func (h *kvHarness) podTerminating(n int32) {
	h.t.Helper()
	d := h.deployment()
	d.Status = appsv1.DeploymentStatus{ObservedGeneration: d.Generation, TerminatingReplicas: &n}
	require.NoError(h.t, h.c.Status().Update(context.Background(), d))
}

func (h *kvHarness) readyReason() string {
	h.t.Helper()
	return apimeta.FindStatusCondition(h.store().Status.Conditions, paasv1beta1.ConditionKVReady).Reason
}

func TestKVStoreReconciler_createsTheOwnedObjectsAndStartsProvisioning(t *testing.T) {
	// Arrange
	h := newKVHarness(t, testKVStore(nil))

	// Act
	h.reconcile()

	// Assert
	kv := h.store()
	require.Contains(t, kv.Finalizers, paasv1beta1.KVStoreFinalizer)
	require.Equal(t, paasv1beta1.KVPhaseProvisioning, kv.Status.Phase)
	require.Equal(t, "sessions.env-e1.svc", kv.Status.Endpoint.Host)
	require.Equal(t, int32(6379), kv.Status.Endpoint.Port)
	require.Equal(t, kv.UID, h.deployment().OwnerReferences[0].UID)
	var svc corev1.Service
	require.NoError(t, h.c.Get(context.Background(), types.NamespacedName{Namespace: "env-e1", Name: "sessions"}, &svc))
	require.Equal(t, kv.UID, svc.OwnerReferences[0].UID)
}

func TestKVStoreReconciler_becomesReadyOnceThePodIsAndNotifiesOnce(t *testing.T) {
	// Arrange
	h := newKVHarness(t, testKVStore(nil))
	h.reconcile()
	h.podsReport(1, 1)

	// Act
	h.reconcile()
	h.reconcile()

	// Assert
	kv := h.store()
	require.Equal(t, paasv1beta1.KVPhaseReady, kv.Status.Phase)
	cond := apimeta.FindStatusCondition(kv.Status.Conditions, paasv1beta1.ConditionKVReady)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	require.Len(t, h.events.events, 1)
	require.Equal(t, "kv.provisioned", h.events.events[0].EventType)
	require.Equal(t, "p1", h.events.events[0].ProjectID)
	require.NotContains(t, h.events.events[0].Payload, "rediss://")
}

func TestKVStoreReconciler_reportsFailedWhenTheDeploymentGivesUp(t *testing.T) {
	// Arrange
	h := newKVHarness(t, testKVStore(nil))
	h.reconcile()
	d := h.deployment()
	d.Status.Conditions = []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded", Message: "image pull"}}
	require.NoError(t, h.c.Status().Update(context.Background(), d))

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.KVPhaseFailed, h.store().Status.Phase)
	require.Len(t, h.events.events, 1)
	require.Equal(t, "kv.failed", h.events.events[0].EventType)
}

func TestKVStoreReconciler_planChangeRecreatesThePodAndShowsUpdating(t *testing.T) {
	// Arrange
	h := newKVHarness(t, testKVStore(nil))
	h.reconcile()
	h.podsReport(1, 1)
	h.reconcile()
	kv := h.store()
	kv.Spec.Plan = paasv1beta1.KVPlanMedium
	require.NoError(t, h.c.Update(context.Background(), kv))
	d := h.deployment() // the Deployment controller has not caught up yet
	d.Status.UpdatedReplicas, d.Status.ReadyReplicas = 0, 0
	require.NoError(t, h.c.Status().Update(context.Background(), d))

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, "1536Mi", h.deployment().Spec.Template.Spec.Containers[0].Resources.Limits.Memory().String())
	require.Equal(t, paasv1beta1.KVPhaseUpdating, h.store().Status.Phase)
	require.Equal(t, "Updating", h.readyReason())
}

func TestKVStoreReconciler_suspendStopsThenResumeStarts(t *testing.T) {
	// Arrange
	h := newKVHarness(t, testKVStore(nil))
	h.reconcile()
	h.podsReport(1, 1)
	h.reconcile()
	kv := h.store()
	kv.Spec.Suspended = true
	require.NoError(t, h.c.Update(context.Background(), kv))

	// Act: the Pod is still there
	h.reconcile()

	// Assert
	require.Equal(t, int32(0), *h.deployment().Spec.Replicas)
	require.Equal(t, paasv1beta1.KVPhaseUpdating, h.store().Status.Phase)
	require.Equal(t, "Stopping", h.readyReason())

	// Act: no live Pod, but the old one is still terminating
	h.podTerminating(1)
	h.reconcile()

	// Assert: not stopped until the Pod is really gone
	require.Equal(t, paasv1beta1.KVPhaseUpdating, h.store().Status.Phase)
	require.Equal(t, "Stopping", h.readyReason())

	// Act: the Pod is gone
	h.podsReport(0, 0)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.KVPhaseStopped, h.store().Status.Phase)

	// Act: resume
	kv = h.store()
	kv.Spec.Suspended = false
	require.NoError(t, h.c.Update(context.Background(), kv))
	h.reconcile()

	// Assert
	require.Equal(t, int32(1), *h.deployment().Spec.Replicas)
	require.Equal(t, "Starting", h.readyReason())
}

func TestKVStoreReconciler_deleteWaitsForThePodsThenReleasesTheFinalizer(t *testing.T) {
	// Arrange
	h := newKVHarness(t, testKVStore(nil))
	h.reconcile()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "kv-abcdefghij-x", Namespace: "env-e1", Labels: map[string]string{paasv1beta1.LabelKVID: "kv-abcdefghij"}}}
	require.NoError(t, h.c.Create(context.Background(), pod))
	require.NoError(t, h.c.Delete(context.Background(), h.store()))

	// Act: the Pod is still running
	res := h.reconcile()

	// Assert
	require.NotZero(t, res.RequeueAfter)
	require.Equal(t, paasv1beta1.KVPhaseDeleting, h.store().Status.Phase)
	require.True(t, apierrors.IsNotFound(h.c.Get(context.Background(), kvKey(), &appsv1.Deployment{})))

	// Act: the Pod is gone
	require.NoError(t, h.c.Delete(context.Background(), pod))
	h.reconcile()

	// Assert
	require.True(t, apierrors.IsNotFound(h.c.Get(context.Background(), kvKey(), &paasv1beta1.KVStore{})))
}
