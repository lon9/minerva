package orchestrator

import (
	"context"
	"fmt"
	"maps"
	"sync"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

const (
	reasonBootstrapped      = "Bootstrapped"
	reasonNamespaceConflict = "NamespaceConflict"
	reasonApplyFailed       = "ApplyFailed"
)

// EnvironmentReconciler creates the env-<environment_id> Namespace with its
// Pod Security labels, NetworkPolicies, ResourceQuota and LimitRange (ADR-0059, ADR-0081).
//
// The Namespace is deleted only when the Environment CR is deleted, which in
// turn happens only through application-admin's OnEnvironmentDeleted hook
// (ADR-0068). Workloads inside are garbage-collected with the Namespace.
type EnvironmentReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	Config Config
	// APIReader reads the isolation policies without an informer. Nil uses Client.
	APIReader client.Reader
	// Audit records the Namespace, RoleBinding and NetworkPolicy changes the Orchestrator makes
	// itself (DES-10, IMP-70). Nil records nothing.
	Audit auditlog.Recorder

	isolationOnce sync.Once
	isolation     *IsolationChecker
}

// isolationChecker is built lazily so the zero-value reconcilers of tests and harnesses get the
// same check production does: there is no way to skip it (ADR-0089).
func (r *EnvironmentReconciler) isolationChecker() *IsolationChecker {
	r.isolationOnce.Do(func() {
		reader := r.APIReader
		if reader == nil {
			reader = r.Client
		}
		r.isolation = &IsolationChecker{Reader: reader}
	})
	return r.isolation
}

// Reconcile drives one Environment to its desired Namespace state.
func (r *EnvironmentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var env paasv1beta1.Environment
	if err := r.Get(ctx, req.NamespacedName, &env); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !env.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.finalize(ctx, &env)
	}
	if controllerutil.AddFinalizer(&env, paasv1beta1.EnvironmentFinalizer) {
		if err := r.Update(ctx, &env); err != nil {
			return ctrl.Result{}, fmt.Errorf("add finalizer: %w", err)
		}
	}

	// An Environment must not become Ready in a cluster that does not enforce the isolation
	// policies (IMP-13). The check repeats on every reconcile, so a policy deleted later is caught,
	// and the requeue picks the Environment up once the policies are installed.
	if err := r.isolationChecker().Check(ctx); err != nil {
		if statusErr := r.setReady(ctx, &env, false, reasonIsolationMissing, err.Error()); statusErr != nil {
			return ctrl.Result{}, fmt.Errorf("%w (also failed to record status: %v)", err, statusErr)
		}
		return ctrl.Result{RequeueAfter: isolationRecheckInterval}, nil
	}

	reason, err := r.apply(ctx, &env)
	if err != nil {
		if statusErr := r.setReady(ctx, &env, false, reason, err.Error()); statusErr != nil {
			return ctrl.Result{}, fmt.Errorf("%w (also failed to record status: %v)", err, statusErr)
		}
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, r.setReady(ctx, &env, true, reasonBootstrapped, "namespace bootstrapped")
}

// finalize requests deletion of the Environment's Namespace, then releases the
// finalizer without waiting for the Namespace to finish terminating. A Namespace
// bound to a different project is never touched.
func (r *EnvironmentReconciler) finalize(ctx context.Context, env *paasv1beta1.Environment) error {
	if !controllerutil.ContainsFinalizer(env, paasv1beta1.EnvironmentFinalizer) {
		return nil
	}
	var ns corev1.Namespace
	err := r.Get(ctx, client.ObjectKey{Name: paasv1beta1.NamespaceName(env.Spec.EnvironmentID)}, &ns)
	switch {
	case apierrors.IsNotFound(err):
	case err != nil:
		return fmt.Errorf("get namespace: %w", err)
	case ns.Labels[paasv1beta1.LabelProjectID] == env.Spec.ProjectID:
		if err := r.Delete(ctx, &ns); client.IgnoreNotFound(err) != nil {
			r.recordSystemEvent(ctx, env, auditActionNamespaceDelete, auditResourceNamespace, ns.Name, auditlog.OutcomeError, auditReasonFailed)
			return fmt.Errorf("delete namespace: %w", err)
		}
		r.recordSystemEvent(ctx, env, auditActionNamespaceDelete, auditResourceNamespace, ns.Name, auditlog.OutcomeSuccess, "")
	}
	controllerutil.RemoveFinalizer(env, paasv1beta1.EnvironmentFinalizer)
	return client.IgnoreNotFound(r.Update(ctx, env))
}

// apply returns the condition reason to record when it fails.
func (r *EnvironmentReconciler) apply(ctx context.Context, env *paasv1beta1.Environment) (string, error) {
	desired := buildNamespace(env, r.Config)
	if err := r.ensureNamespace(ctx, env, desired); err != nil {
		if apierrors.IsConflict(err) {
			return reasonNamespaceConflict, err
		}
		return reasonApplyFailed, err
	}

	ns := desired.Name
	var dbs paasv1beta1.DatabaseList
	if err := r.List(ctx, &dbs, client.InNamespace(ns)); err != nil {
		return reasonApplyFailed, fmt.Errorf("list databases: %w", err)
	}
	var kvs paasv1beta1.KVStoreList
	if err := r.List(ctx, &kvs, client.InNamespace(ns)); err != nil {
		return reasonApplyFailed, fmt.Errorf("list kvstores: %w", err)
	}
	var vols paasv1beta1.VolumeList
	if err := r.List(ctx, &vols, client.InNamespace(ns)); err != nil {
		return reasonApplyFailed, fmt.Errorf("list volumes: %w", err)
	}
	quota := buildResourceQuota(env, r.Config, dbs.Items)
	addKVQuota(quota.Spec.Hard, kvs.Items)
	addVolumeQuota(quota.Spec.Hard, vols.Items)
	objs := []client.Object{quota, buildLimitRange(ns)}
	for _, p := range buildNetworkPolicies(ns, r.Config) {
		objs = append(objs, p)
	}
	for _, p := range buildCiliumPolicies(ns, r.Config) {
		objs = append(objs, p)
	}
	for _, rb := range buildSecretReaderBindings(ns, r.Config) {
		objs = append(objs, rb)
	}
	for _, obj := range objs {
		result, err := r.upsert(ctx, obj)
		r.recordUpsert(ctx, env, obj, result, err)
		if err != nil {
			return reasonApplyFailed, fmt.Errorf("apply %T %s: %w", obj, obj.GetName(), err)
		}
	}
	return "", nil
}

// ensureNamespace creates the Namespace, or reconciles labels on one we own.
// A Namespace bound to a different project is a conflict, never adopted.
func (r *EnvironmentReconciler) ensureNamespace(ctx context.Context, env *paasv1beta1.Environment, desired *corev1.Namespace) error {
	var existing corev1.Namespace
	err := r.Get(ctx, client.ObjectKeyFromObject(desired), &existing)
	if apierrors.IsNotFound(err) {
		if err := r.Create(ctx, desired); err != nil {
			r.recordSystemEvent(ctx, env, auditActionNamespaceCreate, auditResourceNamespace, desired.Name, auditlog.OutcomeError, auditReasonFailed)
			return err
		}
		r.recordSystemEvent(ctx, env, auditActionNamespaceCreate, auditResourceNamespace, desired.Name, auditlog.OutcomeSuccess, "")
		return nil
	}
	if err != nil {
		return err
	}
	if owner := existing.Labels[paasv1beta1.LabelProjectID]; owner != env.Spec.ProjectID {
		r.recordSystemEvent(ctx, env, auditActionNamespaceCreate, auditResourceNamespace, desired.Name, auditlog.OutcomeDenied, auditReasonNamespaceConflict)
		return apierrors.NewConflict(corev1.Resource("namespaces"), existing.Name,
			fmt.Errorf("namespace belongs to project %q, not %q", owner, env.Spec.ProjectID))
	}
	if labelsContain(existing.Labels, desired.Labels) {
		return nil
	}
	if existing.Labels == nil {
		existing.Labels = map[string]string{}
	}
	maps.Copy(existing.Labels, desired.Labels)
	return r.Update(ctx, &existing)
}

// labelsContain reports whether have already carries every label in want.
func labelsContain(have, want map[string]string) bool {
	for k, v := range want {
		if got, ok := have[k]; !ok || got != v {
			return false
		}
	}
	return true
}

// upsert creates obj, or overwrites the spec of the existing one so manual
// edits inside a tenant Namespace are reverted.
func (r *EnvironmentReconciler) upsert(ctx context.Context, desired client.Object) (controllerutil.OperationResult, error) {
	existing := desired.DeepCopyObject().(client.Object)
	return controllerutil.CreateOrUpdate(ctx, r.Client, existing, func() error {
		return copySpec(desired, existing)
	})
}

func copySpec(from, to client.Object) error {
	switch src := from.(type) {
	case *corev1.ResourceQuota:
		to.(*corev1.ResourceQuota).Spec = src.Spec
	case *corev1.LimitRange:
		to.(*corev1.LimitRange).Spec = src.Spec
	case *rbacv1.RoleBinding:
		// roleRef is immutable and fixed per binding name; only the subjects can drift.
		to.(*rbacv1.RoleBinding).Subjects = src.Subjects
	case *networkingv1.NetworkPolicy:
		to.(*networkingv1.NetworkPolicy).Spec = src.Spec
	case *unstructured.Unstructured:
		spec, found, err := unstructured.NestedFieldCopy(src.Object, "spec")
		if err != nil || !found {
			return fmt.Errorf("copySpec: %s has no spec: %v", src.GetName(), err)
		}
		return unstructured.SetNestedField(to.(*unstructured.Unstructured).Object, spec, "spec")
	default:
		return fmt.Errorf("copySpec: unsupported type %T", from)
	}
	return nil
}

func (r *EnvironmentReconciler) setReady(ctx context.Context, env *paasv1beta1.Environment, ready bool, reason, message string) error {
	status := metav1.ConditionTrue
	if !ready {
		status = metav1.ConditionFalse
	}
	updated := env.DeepCopy()
	updated.Status.NamespaceCreated = ready || env.Status.NamespaceCreated
	apimeta.SetStatusCondition(&updated.Status.Conditions, metav1.Condition{
		Type:               paasv1beta1.ConditionNamespaceReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: env.Generation,
	})
	if apiequality.Semantic.DeepEqual(env.Status, updated.Status) {
		return nil
	}
	return r.Status().Update(ctx, updated)
}

// SetupWithManager registers the reconciler for Environment objects.
func (r *EnvironmentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.Environment{}).
		// A Database change resizes the Namespace quota (environment_database_quota.go).
		Watches(&paasv1beta1.Database{}, handler.EnqueueRequestsFromMapFunc(environmentForDatabase)).
		// So does a KVStore (addKVQuota in kvstore_valkey.go).
		Watches(&paasv1beta1.KVStore{}, handler.EnqueueRequestsFromMapFunc(environmentForDatabase)).
		// And so does a Volume (addVolumeQuota in environment_volume_quota.go).
		Watches(&paasv1beta1.Volume{}, handler.EnqueueRequestsFromMapFunc(environmentForDatabase)).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}

// environmentForDatabase maps a Database to the Environment of its Namespace,
// which is named like the Namespace (paasv1beta1.NamespaceName).
func environmentForDatabase(_ context.Context, obj client.Object) []reconcile.Request {
	return []reconcile.Request{{Name: obj.GetNamespace()}}
}
