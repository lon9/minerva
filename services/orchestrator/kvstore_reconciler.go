package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

const (
	// kvDeletePoll is how often a deleting KVStore re-checks that its Pod is gone; the Pod's
	// removal is garbage collection, not an event this controller watches.
	kvDeletePoll = 5 * time.Second

	eventKVProvisioned = "kv.provisioned"
	eventKVFailed      = "kv.failed"
)

// KVStoreReconciler turns a KVStore into a Valkey Deployment and its Service, then maps the Deployment's progress back onto KVStore.status
// (kv-service-design.md ch.3-4, ADR-0154). It needs no operator.
type KVStoreReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	Config Config
	// Notifications receives the project-scoped events of this file; nil discards them.
	Notifications platformevents.Recorder
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
}

func (r *KVStoreReconciler) notifier() platformevents.Recorder {
	if r.Notifications != nil {
		return r.Notifications
	}
	return platformevents.Discard
}

func (r *KVStoreReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Reconcile drives one KVStore to the state its spec describes.
func (r *KVStoreReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var kv paasv1beta1.KVStore
	if err := r.Get(ctx, req.NamespacedName, &kv); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !kv.DeletionTimestamp.IsZero() {
		requeue, err := r.finalize(ctx, &kv)
		return ctrl.Result{RequeueAfter: requeue}, err
	}
	if controllerutil.AddFinalizer(&kv, paasv1beta1.KVStoreFinalizer) {
		if err := r.Update(ctx, &kv); err != nil {
			return ctrl.Result{}, err
		}
	}
	err := r.reconcileKV(ctx, &kv)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: conflictRequeueDelay}, nil
	}
	return ctrl.Result{}, err
}

func (r *KVStoreReconciler) reconcileKV(ctx context.Context, kv *paasv1beta1.KVStore) error {
	desired, err := buildValkey(kv, r.Config)
	if err != nil {
		return r.setStatus(ctx, kv, kvObservation{Phase: paasv1beta1.KVPhaseFailed, Reason: reasonKVDeploymentFailed, Message: err.Error()})
	}
	// The Secrets are kv-admin's (pkg/kvsecret), as a Database's credentials are database-admin's.
	// The Pod mounts the server Secret and waits in ContainerCreating until it exists, so the
	// store stays Provisioning without this controller ever touching a Secret.
	if err := r.ensureService(ctx, kv); err != nil {
		return err
	}
	if err := r.ensureDeployment(ctx, kv, desired); err != nil {
		return err
	}
	var dep appsv1.Deployment
	err = r.Get(ctx, client.ObjectKeyFromObject(kv), &dep)
	switch {
	case apierrors.IsNotFound(err):
		return r.setStatus(ctx, kv, observeKV(kv, nil, ""))
	case err != nil:
		return err
	}
	return r.setStatus(ctx, kv, observeKV(kv, &dep, r.readyReason(kv)))
}

func (r *KVStoreReconciler) readyReason(kv *paasv1beta1.KVStore) string {
	if c := apimeta.FindStatusCondition(kv.Status.Conditions, paasv1beta1.ConditionKVReady); c != nil {
		return c.Reason
	}
	return ""
}

func (r *KVStoreReconciler) ensureDeployment(ctx context.Context, kv *paasv1beta1.KVStore, desired *appsv1.Deployment) error {
	if err := controllerutil.SetControllerReference(kv, desired, r.Scheme()); err != nil {
		return err
	}
	return ensureObject(ctx, r.Client, desired, desiredHash(desired.Spec), func(existing, want client.Object) {
		e, w := existing.(*appsv1.Deployment), want.(*appsv1.Deployment)
		e.Spec = w.Spec
		e.Labels = mergeLabels(e.Labels, w.Labels)
	})
}

func (r *KVStoreReconciler) ensureService(ctx context.Context, kv *paasv1beta1.KVStore) error {
	desired := buildValkeyService(kv)
	if err := controllerutil.SetControllerReference(kv, desired, r.Scheme()); err != nil {
		return err
	}
	return ensureObject(ctx, r.Client, desired, desiredHash(desired.Spec), func(existing, want client.Object) {
		e, w := existing.(*corev1.Service), want.(*corev1.Service)
		// ClusterIP is allocated by the API server and immutable; only the parts we own move.
		e.Spec.Selector, e.Spec.Ports = w.Spec.Selector, w.Spec.Ports
		e.Labels = mergeLabels(e.Labels, w.Labels)
	})
}

// finalize deletes what the KVStore made and holds it until its Pods are gone, so a KVStore
// recreated under the same name never meets the old Pod.
func (r *KVStoreReconciler) finalize(ctx context.Context, kv *paasv1beta1.KVStore) (time.Duration, error) {
	if !controllerutil.ContainsFinalizer(kv, paasv1beta1.KVStoreFinalizer) {
		return 0, nil
	}
	objs := []client.Object{
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: kv.Name, Namespace: kv.Namespace}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: kv.Spec.Name, Namespace: kv.Namespace}},
	}
	for _, o := range objs {
		if err := r.Delete(ctx, o, client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
			return 0, fmt.Errorf("delete %T %s: %w", o, o.GetName(), err)
		}
	}
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(kv.Namespace), client.MatchingLabels{paasv1beta1.LabelKVID: kv.Name}); err != nil {
		return 0, err
	}
	var dep appsv1.Deployment
	depErr := r.Get(ctx, client.ObjectKeyFromObject(kv), &dep)
	if depErr != nil && !apierrors.IsNotFound(depErr) {
		return 0, depErr
	}
	if len(pods.Items) > 0 || depErr == nil {
		return kvDeletePoll, r.setStatus(ctx, kv, kvObservation{Phase: paasv1beta1.KVPhaseDeleting, Reason: reasonKVDeleting, Message: "waiting for the Pod to be removed"})
	}
	controllerutil.RemoveFinalizer(kv, paasv1beta1.KVStoreFinalizer)
	return 0, client.IgnoreNotFound(r.Update(ctx, kv))
}

// setStatus records the observation, skipping the write when nothing changed.
func (r *KVStoreReconciler) setStatus(ctx context.Context, kv *paasv1beta1.KVStore, obs kvObservation) error {
	updated := kv.DeepCopy()
	updated.Status.ObservedGeneration = kv.Generation
	updated.Status.Phase = obs.Phase
	updated.Status.Endpoint = kvEndpoint(kv)
	ready := metav1.ConditionFalse
	if obs.Phase == paasv1beta1.KVPhaseReady {
		ready = metav1.ConditionTrue
	}
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionKVReady, Status: ready, Reason: obs.Reason, Message: obs.Message, ObservedGeneration: kv.Generation,
	}, r.now())
	if equality.Semantic.DeepEqual(kv.Status, updated.Status) {
		return nil
	}
	if err := r.Status().Update(ctx, updated); err != nil {
		return err
	}
	// Judged against the status before this write, so each transition is reported once.
	r.notify(ctx, kv, kv.Status, obs)
	kv.Status = updated.Status
	kv.ResourceVersion = updated.ResourceVersion
	return nil
}

// notify records a project-scoped event for the first Ready and for the Deployment giving up.
// The payload names the store but never carries the connection details.
func (r *KVStoreReconciler) notify(ctx context.Context, kv *paasv1beta1.KVStore, before paasv1beta1.KVStoreStatus, obs kvObservation) {
	var eventType string
	var severity platformevents.Severity
	switch {
	case obs.Phase == paasv1beta1.KVPhaseReady && (before.Phase == "" || before.Phase == paasv1beta1.KVPhaseProvisioning):
		eventType, severity = eventKVProvisioned, platformevents.SeverityInfo
	case obs.Phase == paasv1beta1.KVPhaseFailed && before.Phase != paasv1beta1.KVPhaseFailed:
		eventType, severity = eventKVFailed, platformevents.SeverityError
	default:
		return
	}
	payload, err := json.Marshal(map[string]string{
		"kv_store_id": kv.Name, "display_name": kv.Spec.DisplayName, "environment_id": kv.Labels[paasv1beta1.LabelEnvironmentID],
		"reason": obs.Reason, "message": truncate(obs.Message, maxNotificationMessageBytes),
	})
	if err != nil {
		return
	}
	r.notifier().Record(ctx, platformevents.Event{
		EventType: eventType,
		Scope:     platformevents.ScopeProject,
		Severity:  severity,
		ProjectID: kv.Labels[paasv1beta1.LabelProjectID],
		Payload:   string(payload),
	})
}

// SetupWithManager registers the reconciler for KVStore objects, waking it for the objects it
// owns.
func (r *KVStoreReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.KVStore{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
