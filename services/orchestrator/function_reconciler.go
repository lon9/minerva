package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

const (
	reasonNoActiveVersion  = "NoActiveVersion"
	reasonVersionNotFound  = "VersionNotFound"
	reasonVersionNotReady  = "VersionNotReady"
	reasonBuildMissing     = "BuildMissing"
	reasonVersionServing   = "VersionServing"
	reasonKnativeCondition = "Ready"
)

// FunctionReconciler turns a Function and its active FunctionVersion into a
// Knative Configuration (never a Knative Service, ADR-0108) and maps the
// Configuration's progress back onto the Version's and the Function's status
// (function-design.md ch.4).
//
// Like the ApplicationReconciler it is keyed on the owner: Activate and
// Rollback are writes to Function.spec.activeVersionRef.
type FunctionReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	Config        Config
	Notifications platformevents.Recorder
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
	// HostnameIndexed is set by SetupWithManager once the Function hostname field index is
	// registered; it also means the Application index is (ApplicationReconciler registers it).
	HostnameIndexed bool
}

func (r *FunctionReconciler) notifier() platformevents.Recorder {
	if r.Notifications != nil {
		return r.Notifications
	}
	return platformevents.Discard
}

func (r *FunctionReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Reconcile drives one Function to the state its activeVersionRef describes.
func (r *FunctionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var fn paasv1beta1.Function
	if err := r.Get(ctx, req.NamespacedName, &fn); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !fn.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	requeue, err := r.reconcileWorkload(ctx, &fn)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: conflictRequeueDelay}, nil
	}
	return ctrl.Result{RequeueAfter: requeue}, err
}

// reconcileWorkload returns how long to wait before reconciling again, zero
// when nothing is pending.
func (r *FunctionReconciler) reconcileWorkload(ctx context.Context, fn *paasv1beta1.Function) (time.Duration, error) {
	if err := r.ensureServiceAccount(ctx, fn); err != nil {
		return 0, err
	}
	suspended, err := environmentSuspended(ctx, r.Client, fn.Namespace)
	if err != nil {
		return 0, err
	}
	if err := r.ensureSchedules(ctx, fn, suspended); err != nil {
		return 0, err
	}
	lost, err := r.losesHostname(ctx, fn)
	if err != nil {
		return 0, err
	}
	if lost {
		return 0, r.setStatus(ctx, fn, functionObservation{Reason: reasonHostnameConflict,
			Message: fmt.Sprintf("hostname %s is already held by an older Function or Application", fn.Labels[paasv1beta1.LabelHostname])})
	}
	if fn.Spec.ActiveVersionRef == "" {
		return 0, r.setStatus(ctx, fn, functionObservation{Reason: reasonNoActiveVersion, Message: "no FunctionVersion is active"})
	}
	var ver paasv1beta1.FunctionVersion
	if err := r.Get(ctx, types.NamespacedName{Namespace: fn.Namespace, Name: fn.Spec.ActiveVersionRef}, &ver); err != nil {
		if apierrors.IsNotFound(err) {
			return 0, r.setStatus(ctx, fn, functionObservation{Reason: reasonVersionNotFound, Message: fmt.Sprintf("FunctionVersion %s does not exist", fn.Spec.ActiveVersionRef)})
		}
		return 0, err
	}
	image, err := buildImage(ctx, r.Client, fn.Namespace, ver.Spec.BuildRef)
	if err != nil {
		return 0, err
	}
	if image == "" {
		return 0, r.setStatus(ctx, fn, functionObservation{Reason: reasonBuildMissing, Message: fmt.Sprintf("Build %s has no image", ver.Spec.BuildRef)})
	}
	cfg, err := getConfigRevision(ctx, r.Client, ver.Namespace, ver.Spec.ConfigRef)
	if apierrors.IsNotFound(err) {
		return 0, r.setStatus(ctx, fn, functionObservation{Reason: reasonConfigNotFound, Message: fmt.Sprintf("ConfigRevision %q does not exist", ver.Spec.ConfigRef)})
	}
	if err != nil {
		return 0, err
	}
	desired := buildFunctionConfiguration(fn, &ver, image, r.Config.WorkloadIdentityAudience, r.Config.GatewayURL, cfg)
	if err := r.releaseRetainedRevision(ctx, desired); err != nil {
		return 0, err
	}
	if err := r.applyConfiguration(ctx, desired); err != nil {
		return 0, err
	}
	live := &unstructured.Unstructured{}
	live.SetGroupVersionKind(FunctionConfigurationGVK)
	if err := r.Get(ctx, client.ObjectKeyFromObject(desired), live); err != nil {
		return 0, err
	}
	obs := observeConfiguration(live, functionRevisionName(fn, &ver))
	obs.Version = &ver
	if obs.Phase == paasv1beta1.FunctionVersionPending {
		if obs, err = r.diagnosePreparing(ctx, fn, functionRevisionName(fn, &ver), obs); err != nil {
			return 0, err
		}
	}
	if err := r.setStatus(ctx, fn, obs); err != nil {
		return 0, err
	}
	if suspended {
		// A suspended Environment closes the Function's door (DES-20): without a public route
		// nothing reaches the Revision, and Knative scales it to zero when idle. The route
		// comes back on resume.
		if err := r.unpublish(ctx, fn); err != nil {
			return 0, err
		}
		return 0, r.setRoute(ctx, fn, nil)
	}
	// Traffic follows currentVersionRef, so a rollout in progress keeps the
	// route on the Revision that already serves.
	requeue, err := r.ensureRouting(ctx, fn)
	if err != nil {
		return 0, err
	}
	if obs.Phase != paasv1beta1.FunctionVersionReady {
		return requeue, nil
	}
	if err := r.pruneRevisions(ctx, fn); err != nil {
		return 0, err
	}
	return requeue, r.pruneFunctionVersions(ctx, fn)
}

// ensureServiceAccount creates the Function's ServiceAccount once; the Pod's
// projected token is minted for it.
func (r *FunctionReconciler) ensureServiceAccount(ctx context.Context, fn *paasv1beta1.Function) error {
	err := r.Create(ctx, buildFunctionServiceAccount(fn))
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return nil
}

// applyConfiguration writes the Configuration only when its template changed:
// every template write is a new Revision, and an unchanged one would churn
// Knative for nothing.
func (r *FunctionReconciler) applyConfiguration(ctx context.Context, desired *unstructured.Unstructured) error {
	template, _, _ := unstructured.NestedMap(desired.Object, "spec", "template")
	return ensureObject(ctx, r.Client, desired, desiredHash(template), func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
		e.SetLabels(mergeLabels(e.GetLabels(), w.GetLabels()))
	})
}

// functionObservation is what the Configuration says about the active Version.
type functionObservation struct {
	// Phase is the active Version's phase; empty means "no Version to update".
	Phase   paasv1beta1.FunctionVersionPhase
	Reason  string
	Message string
	Version *paasv1beta1.FunctionVersion
}

// observeConfiguration maps a Knative Configuration's status onto the Version
// pinned to revision. A status Knative has not yet recomputed for the current
// generation is treated as "still preparing" rather than trusted.
func observeConfiguration(cfg *unstructured.Unstructured, revision string) functionObservation {
	pending := functionObservation{Phase: paasv1beta1.FunctionVersionPending, Reason: reasonVersionNotReady, Message: "waiting for Knative to prepare the Revision"}
	observed, _, _ := unstructured.NestedInt64(cfg.Object, "status", "observedGeneration")
	if observed != cfg.GetGeneration() {
		return pending
	}
	if ready, _, _ := unstructured.NestedString(cfg.Object, "status", "latestReadyRevisionName"); ready == revision {
		return functionObservation{Phase: paasv1beta1.FunctionVersionReady, Reason: reasonVersionServing}
	}
	conds, _, _ := unstructured.NestedSlice(cfg.Object, "status", "conditions")
	for _, c := range conds {
		m, ok := c.(map[string]any)
		if !ok || m["type"] != reasonKnativeCondition || m["status"] != "False" {
			continue
		}
		message, _ := m["message"].(string)
		reason := reasonVersionNotReady
		switch lower := strings.ToLower(message); {
		case strings.Contains(lower, "non-root") || strings.Contains(lower, "runasnonroot"):
			reason = reasonNonRootRequired
		case strings.Contains(lower, messageExceededQuota):
			reason = reasonQuotaExceeded
		}
		return functionObservation{Phase: paasv1beta1.FunctionVersionFailed, Reason: reason, Message: message}
	}
	return pending
}

// setStatus records the observation on the active Version, supersedes the
// Versions it replaced, and updates the Function. currentVersionRef only
// advances once the active Version is Ready, so traffic never moves ahead of
// the Revision that can serve it.
func (r *FunctionReconciler) setStatus(ctx context.Context, fn *paasv1beta1.Function, obs functionObservation) error {
	current := fn.Status.CurrentVersionRef
	if obs.Version != nil {
		previous := obs.Version.Status.Phase
		if err := r.setVersionStatus(ctx, obs.Version, obs); err != nil {
			return err
		}
		// Notified as soon as the phase is persisted: a retry of a later
		// failed write sees it already reached (REL-009).
		if previous != obs.Phase {
			r.notify(ctx, fn, obs)
		}
		if obs.Phase == paasv1beta1.FunctionVersionReady {
			current = obs.Version.Name
			if err := r.supersedeOthers(ctx, fn, obs.Version); err != nil {
				return err
			}
		}
		return r.setFunctionStatus(ctx, fn, current, obs)
	}
	return r.setFunctionStatus(ctx, fn, current, obs)
}

func (r *FunctionReconciler) setFunctionStatus(ctx context.Context, fn *paasv1beta1.Function, current string, obs functionObservation) error {
	updated := fn.DeepCopy()
	updated.Status.ObservedGeneration = fn.Generation
	updated.Status.CurrentVersionRef = current
	updated.Status.ServiceAccountName = fn.Name
	updated.Status.Hostname = ""
	if obs.Reason != reasonHostnameConflict {
		updated.Status.Hostname = functionHostname(fn, r.Config.AppsBaseDomain)
	} else {
		// The hostname belongs to an older claimant: custom domains pointing at
		// this Function must stop serving too (ADR-0112).
		updated.Status.Route = nil
	}
	ready := metav1.ConditionFalse
	if obs.Phase == paasv1beta1.FunctionVersionReady {
		ready = metav1.ConditionTrue
	}
	now := r.now()
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionFunctionReady, Status: ready, Reason: obs.reasonOrDefault(), Message: obs.Message, ObservedGeneration: fn.Generation,
	}, now)
	if obs.Phase == paasv1beta1.FunctionVersionFailed {
		upsertCondition(&updated.Status.Conditions, metav1.Condition{
			Type: paasv1beta1.ConditionFunctionDegraded, Status: metav1.ConditionTrue, Reason: obs.Reason, Message: obs.Message, ObservedGeneration: fn.Generation,
		}, now)
	} else {
		apimeta.RemoveStatusCondition(&updated.Status.Conditions, paasv1beta1.ConditionFunctionDegraded)
	}
	if equality.Semantic.DeepEqual(fn.Status, updated.Status) {
		return nil
	}
	if err := r.Status().Update(ctx, updated); err != nil {
		return err
	}
	fn.Status = updated.Status
	fn.ResourceVersion = updated.ResourceVersion
	return nil
}

func (o functionObservation) reasonOrDefault() string {
	if o.Reason == "" {
		return reasonVersionNotReady
	}
	return o.Reason
}

func (r *FunctionReconciler) setVersionStatus(ctx context.Context, ver *paasv1beta1.FunctionVersion, obs functionObservation) error {
	updated := ver.DeepCopy()
	updated.Status.Phase = obs.Phase
	status := metav1.ConditionFalse
	if obs.Phase == paasv1beta1.FunctionVersionReady {
		status = metav1.ConditionTrue
	}
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionFunctionReady, Status: status, Reason: obs.reasonOrDefault(), Message: obs.Message, ObservedGeneration: ver.Generation,
	}, r.now())
	return r.updateVersionStatus(ctx, ver, updated)
}

func (r *FunctionReconciler) updateVersionStatus(ctx context.Context, old, updated *paasv1beta1.FunctionVersion) error {
	if equality.Semantic.DeepEqual(old.Status, updated.Status) {
		return nil
	}
	if err := r.Status().Update(ctx, updated); err != nil {
		return err
	}
	old.Status = updated.Status
	old.ResourceVersion = updated.ResourceVersion
	return nil
}

// supersedeOthers marks the Function's other Ready Versions as Superseded now
// that current is the one serving.
func (r *FunctionReconciler) supersedeOthers(ctx context.Context, fn *paasv1beta1.Function, current *paasv1beta1.FunctionVersion) error {
	var list paasv1beta1.FunctionVersionList
	if err := r.List(ctx, &list, client.InNamespace(fn.Namespace)); err != nil {
		return err
	}
	for i := range list.Items {
		other := &list.Items[i]
		if other.Name == current.Name || other.Spec.FunctionRef != fn.Name || other.Status.Phase != paasv1beta1.FunctionVersionReady {
			continue
		}
		updated := other.DeepCopy()
		updated.Status.Phase = paasv1beta1.FunctionVersionSuperseded
		upsertCondition(&updated.Status.Conditions, metav1.Condition{
			Type: paasv1beta1.ConditionFunctionReady, Status: metav1.ConditionFalse, Reason: reasonReplaced,
			Message: "replaced by " + current.Name, ObservedGeneration: other.Generation,
		}, r.now())
		if err := r.updateVersionStatus(ctx, other, updated); err != nil {
			return err
		}
	}
	return nil
}

// versionToFunctionRequest maps a FunctionVersion event to its Function.
func versionToFunctionRequest(_ context.Context, obj client.Object) []ctrl.Request {
	ver, ok := obj.(*paasv1beta1.FunctionVersion)
	if !ok || ver.Spec.FunctionRef == "" {
		return nil
	}
	return []ctrl.Request{{Namespace: ver.Namespace, Name: ver.Spec.FunctionRef}}
}

// buildToFunctionRequests wakes the Functions whose Versions use a Build that
// has just produced an image, so one parked on BuildMissing does not stay stuck.
func (r *FunctionReconciler) buildToFunctionRequests(ctx context.Context, obj client.Object) []ctrl.Request {
	build, ok := obj.(*paasv1beta1.Build)
	if !ok || build.Status.ImageRef == "" {
		return nil
	}
	var versions paasv1beta1.FunctionVersionList
	if err := r.List(ctx, &versions, client.InNamespace(build.Namespace)); err != nil {
		log.FromContext(ctx).Error(err, "listing FunctionVersions for Build", "build", build.Name)
		return nil
	}
	var reqs []ctrl.Request
	for i := range versions.Items {
		if v := &versions.Items[i]; v.Spec.BuildRef == build.Name && v.Spec.FunctionRef != "" {
			reqs = append(reqs, ctrl.Request{Namespace: v.Namespace, Name: v.Spec.FunctionRef})
		}
	}
	return reqs
}

// hostnameClaimantToFunctionRequests wakes the Functions that claim the same
// hostname as obj. It is fed deletions of Functions and Applications so a
// Function parked on HostnameConflict takes the hostname over once the older
// claimant is gone, instead of waiting for an unrelated event.
func (r *FunctionReconciler) hostnameClaimantToFunctionRequests(ctx context.Context, obj client.Object) []ctrl.Request {
	label := obj.GetLabels()[paasv1beta1.LabelHostname]
	if label == "" {
		return nil
	}
	functions, err := r.functionClaimants(ctx, label)
	if err != nil {
		return nil
	}
	var reqs []ctrl.Request
	for i := range functions.Items {
		fn := &functions.Items[i]
		reqs = append(reqs, ctrl.Request{Namespace: fn.Namespace, Name: fn.Name})
	}
	return reqs
}

// deletionsOnly passes only delete events: a claimant that goes away is the
// only change that can hand a hostname to a waiting Function.
var deletionsOnly = builder.WithPredicates(predicate.Funcs{
	CreateFunc:  func(event.CreateEvent) bool { return false },
	UpdateFunc:  func(event.UpdateEvent) bool { return false },
	GenericFunc: func(event.GenericEvent) bool { return false },
})

// SetupWithManager registers the reconciler for Function objects, waking it for
// the Versions, Builds, ServiceAccounts and Knative Configurations that belong
// to one, and for the deletion of a Function or Application claiming its hostname. It must only be called when the Knative CRDs exist (KnativeEnabled).
func (r *FunctionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	configuration := &unstructured.Unstructured{}
	configuration.SetGroupVersionKind(FunctionConfigurationGVK)
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &paasv1beta1.Function{}, FunctionHostnameIndex, functionHostnameIndexer); err != nil {
		return fmt.Errorf("index Function hostname: %w", err)
	}
	r.HostnameIndexed = true
	return ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.Function{}).
		Owns(&corev1.ServiceAccount{}).
		Owns(&batchv1.CronJob{}).
		Owns(configuration).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(podToFunctionRequest)).
		Watches(&paasv1beta1.FunctionVersion{}, handler.EnqueueRequestsFromMapFunc(versionToFunctionRequest)).
		Watches(&paasv1beta1.Build{}, handler.EnqueueRequestsFromMapFunc(r.buildToFunctionRequests)).
		Watches(&paasv1beta1.Environment{}, handler.EnqueueRequestsFromMapFunc(
			environmentToRequests(r.Client, func() client.ObjectList { return &paasv1beta1.FunctionList{} }))).
		Watches(&paasv1beta1.Function{}, handler.EnqueueRequestsFromMapFunc(r.hostnameClaimantToFunctionRequests), deletionsOnly).
		Watches(&paasv1beta1.Application{}, handler.EnqueueRequestsFromMapFunc(r.hostnameClaimantToFunctionRequests), deletionsOnly).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}

// diagnosePreparing refines a Version that Knative still reports as preparing
// with the reason one of the Revision's Pods cannot start. Knative keeps the
// Configuration at "Deploying" while a Pod crash-loops, so without this the
// Function sits at VersionNotReady. Phase stays Pending: the Revision may
// recover.
func (r *FunctionReconciler) diagnosePreparing(ctx context.Context, fn *paasv1beta1.Function, revision string, obs functionObservation) (functionObservation, error) {
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(fn.Namespace), client.MatchingLabels{knativeConfigurationLabel: fn.Name, knativeRevisionLabel: revision}); err != nil {
		return obs, err
	}
	for i := range pods.Items {
		if reason, message, ok := diagnosePod(&pods.Items[i]); ok {
			obs.Reason, obs.Message = reason, message
			break
		}
	}
	return obs, nil
}

// podToFunctionRequest wakes the Function whose Knative Revision Pod is stuck.
// Such a Pod changes no Configuration status, so nothing else would re-run the
// diagnosis.
func podToFunctionRequest(_ context.Context, obj client.Object) []ctrl.Request {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return nil
	}
	fn := pod.Labels[knativeConfigurationLabel]
	if fn == "" || !podNeedsDiagnosis(pod) {
		return nil
	}
	return []ctrl.Request{{Namespace: pod.Namespace, Name: fn}}
}
