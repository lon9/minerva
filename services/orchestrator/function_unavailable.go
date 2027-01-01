package orchestrator

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	reasonKnativeUnavailable  = "KnativeUnavailable"
	messageKnativeUnavailable = "Knative Serving is not available in this cluster (PLATFORM_KNATIVE_ENABLED is off)"
)

// FunctionUnavailableReconciler stands in for the FunctionReconciler in
// clusters without Knative Serving's CRDs (PLATFORM_KNATIVE_ENABLED off,
// ADR-0108). It touches no Knative resource; it only reports on each Function
// that nothing will serve it, so the status reads KnativeUnavailable instead of
// staying empty forever.
type FunctionUnavailableReconciler struct {
	client.Client
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
}

// Reconcile marks one Function Ready=False with reason KnativeUnavailable.
func (r *FunctionUnavailableReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var fn paasv1beta1.Function
	if err := r.Get(ctx, req.NamespacedName, &fn); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !fn.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	updated := fn.DeepCopy()
	updated.Status.ObservedGeneration = fn.Generation
	updated.Status.Hostname = ""
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionFunctionReady, Status: metav1.ConditionFalse,
		Reason: reasonKnativeUnavailable, Message: messageKnativeUnavailable, ObservedGeneration: fn.Generation,
	}, now())
	if equality.Semantic.DeepEqual(fn.Status, updated.Status) {
		return ctrl.Result{}, nil
	}
	if err := r.Status().Update(ctx, updated); err != nil {
		if apierrors.IsConflict(err) {
			return ctrl.Result{RequeueAfter: conflictRequeueDelay}, nil
		}
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

// SetupWithManager registers the reconciler for Function objects.
func (r *FunctionUnavailableReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("function-unavailable").
		For(&paasv1beta1.Function{}).
		Complete(r)
}
