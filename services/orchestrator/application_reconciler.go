package orchestrator

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

// conflictRequeueDelay is how long to wait after a write conflict before retrying.
const conflictRequeueDelay = time.Second

const (
	reasonNoActiveRelease           = "NoActiveRelease"
	reasonReleaseNotFound           = "ReleaseNotFound"
	reasonImageUnavailable          = "ImageUnavailable"
	reasonConfigNotFound            = "ConfigNotFound"
	reasonCanaryUnavailable         = "CanaryUnavailable"
	reasonInvalidAnalysisProfile    = "InvalidAnalysisProfile"
	reasonStrategyChangeUnsupported = "StrategyChangeUnsupported"
	reasonSuspended                 = "Suspended"
	reasonHostnameConflict          = "HostnameConflict"
	// reasonWorkerStrategyUnsupported: a worker has no traffic to shift, so only
	// RollingUpdate applies (ADR-0085). CreateRelease refuses the rest.
	reasonWorkerStrategyUnsupported = "WorkerStrategyUnsupported"
	// reasonVolumeStrategyUnsupported: an Application with a Volume cannot be a Canary, which runs
	// two Pods side by side while a ReadWriteOnce Volume has one holder (ADR-0176).
	reasonVolumeStrategyUnsupported = "VolumeStrategyUnsupported"
	// reasonInvalidContainer: the container spec does not fit the Application's
	// kind (a web Release without a port, a worker with an http probe or a tcp
	// probe but no port). CreateRelease refuses these; this catches a Release written some
	// other way, which the API server would otherwise reject on every reconcile.
	reasonInvalidContainer = "InvalidContainer"

	// annotationDesiredHash records the hash of what the Orchestrator last
	// wrote, so an unchanged desired state is not rewritten. That matters most
	// for the Deployment: any template write starts a new Flagger rollout.
	annotationDesiredHash = "paas.dev/desired-hash"
	// annotationSkipAnalysisRelease marks the Release a Canary's skipAnalysis
	// was switched on for (a Rollback). skipAnalysis must go back off once that
	// Release is Active, or every later release would be promoted unchecked
	// (spike plan item 6).
	annotationSkipAnalysisRelease = "paas.dev/skip-analysis-release"
	// annotationSuspended marks a Deployment the Orchestrator has scaled to zero
	// for spec.suspended, so resuming knows to restore its replicas.
	annotationSuspended = "paas.dev/suspended"
)

// ApplicationReconciler turns an Application and its active Release into a
// Deployment (plus Service and HPA, or a Flagger Canary) and maps the rollout's
// progress back onto the Releases' and the Application's status (design doc 5章).
//
// It is keyed on the Application: Promote, Rollback and scaling changes are all
// writes to the Application, and Release/Deployment/Canary changes are mapped
// back to it.
type ApplicationReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	// HostnameIndexed is set by SetupWithManager once the hostname field index is registered.
	HostnameIndexed bool
	// ReleasesIndexed is set by SetupWithManager once the Release applicationRef field index is registered.
	ReleasesIndexed bool
	client.Client
	Config        Config
	Notifications platformevents.Recorder
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
}

func (r *ApplicationReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *ApplicationReconciler) notifier() platformevents.Recorder {
	if r.Notifications != nil {
		return r.Notifications
	}
	return platformevents.Discard
}

// Reconcile drives one Application to the state its activeReleaseRef describes,
// then prunes Releases beyond the retention limit (ADR-0083 1.).
func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var app paasv1beta1.Application
	if err := r.Get(ctx, req.NamespacedName, &app); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !app.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	// A suspended Environment stops the Application as if the user had (DES-20). The override
	// lives in this copy only; spec.suspended is never written back, so a resume restores
	// exactly what the user had.
	suspended, err := environmentSuspended(ctx, r.Client, app.Namespace)
	if err != nil {
		return ctrl.Result{}, err
	}
	if suspended {
		app.Spec.Suspended = true
	}
	res, err := r.reconcileWorkload(ctx, &app)
	if err == nil {
		err = r.pruneReleases(ctx, &app)
	}
	if apierrors.IsConflict(err) {
		// Another writer got in between our read and write. The informer is
		// about to deliver the newer object, so retry without an error log.
		return ctrl.Result{RequeueAfter: conflictRequeueDelay}, nil
	}
	return res, err
}

func (r *ApplicationReconciler) reconcileWorkload(ctx context.Context, app *paasv1beta1.Application) (ctrl.Result, error) {
	if err := r.ensureServiceAccount(ctx, app); err != nil {
		return ctrl.Result{}, err
	}
	lost, err := r.losesHostname(ctx, app)
	if err != nil {
		return ctrl.Result{}, err
	}
	if lost {
		return ctrl.Result{}, r.setNotReady(ctx, app, reasonHostnameConflict,
			fmt.Sprintf("hostname %s is already held by an older Application", app.Labels[paasv1beta1.LabelHostname]))
	}
	if err := r.withdrawStalePublicRoute(ctx, app); err != nil {
		return ctrl.Result{}, err
	}
	if app.Spec.ActiveReleaseRef == "" {
		return ctrl.Result{}, r.setNotReady(ctx, app, reasonNoActiveRelease, "no Release is active")
	}
	var rel paasv1beta1.Release
	if err := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: app.Spec.ActiveReleaseRef}, &rel); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.setNotReady(ctx, app, reasonReleaseNotFound, fmt.Sprintf("Release %s does not exist", app.Spec.ActiveReleaseRef))
		}
		return ctrl.Result{}, err
	}
	image, err := r.imageOf(ctx, &rel)
	if err != nil {
		return ctrl.Result{}, err
	}
	if image == "" {
		return ctrl.Result{}, r.setNotReady(ctx, app, reasonImageUnavailable, fmt.Sprintf("Build %s has no image", rel.Spec.BuildRef))
	}
	return r.rollout(ctx, app, &rel, image)
}

// imageOf returns the Build's pushed image, or "" while there is none.
func (r *ApplicationReconciler) imageOf(ctx context.Context, rel *paasv1beta1.Release) (string, error) {
	return buildImage(ctx, r.Client, rel.Namespace, rel.Spec.BuildRef)
}

// buildImage returns the image the named Build pushed, or "" while it has none
// or does not exist.
func buildImage(ctx context.Context, c client.Reader, namespace, name string) (string, error) {
	var b paasv1beta1.Build
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &b)
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return b.Status.ImageRef, nil
}

// releaseToApplicationRequest maps a Release event to its Application.
func releaseToApplicationRequest(_ context.Context, obj client.Object) []ctrl.Request {
	rel, ok := obj.(*paasv1beta1.Release)
	if !ok || rel.Spec.ApplicationRef == "" {
		return nil
	}
	return []ctrl.Request{{Namespace: rel.Namespace, Name: rel.Spec.ApplicationRef}}
}

// hostnameClaimantToApplicationRequests wakes the Applications that claim the
// same hostname as obj. It is fed Application deletions so one parked on
// HostnameConflict takes the hostname over once the older claimant is gone.
func (r *ApplicationReconciler) hostnameClaimantToApplicationRequests(ctx context.Context, obj client.Object) []ctrl.Request {
	label := obj.GetLabels()[paasv1beta1.LabelHostname]
	if label == "" {
		return nil
	}
	apps, err := r.hostnameClaimants(ctx, label)
	if err != nil {
		return nil
	}
	var reqs []ctrl.Request
	for i := range apps.Items {
		reqs = append(reqs, ctrl.Request{Namespace: apps.Items[i].Namespace, Name: apps.Items[i].Name})
	}
	return reqs
}

// buildToApplicationRequests wakes the Applications whose Releases use a Build
// that has just produced an image. Without it an Application parked on
// ImageUnavailable would stay stuck until something else touched it.
func (r *ApplicationReconciler) buildToApplicationRequests(ctx context.Context, obj client.Object) []ctrl.Request {
	build, ok := obj.(*paasv1beta1.Build)
	if !ok || build.Status.ImageRef == "" {
		return nil
	}
	var releases paasv1beta1.ReleaseList
	if err := r.List(ctx, &releases, client.InNamespace(build.Namespace)); err != nil {
		log.FromContext(ctx).Error(err, "listing Releases for Build", "build", build.Name)
		return nil
	}
	var reqs []ctrl.Request
	for i := range releases.Items {
		rel := &releases.Items[i]
		if rel.Spec.BuildRef == build.Name && rel.Spec.ApplicationRef != "" {
			reqs = append(reqs, ctrl.Request{Namespace: rel.Namespace, Name: rel.Spec.ApplicationRef})
		}
	}
	return reqs
}

// SetupWithManager registers the reconciler for Application objects, waking it
// for the Releases, Builds, Deployments, Services, HPAs, config-error Pods,
// IngressRoutes and (when Flagger is enabled)
// Canaries that belong to one.
func (r *ApplicationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &paasv1beta1.Application{}, ApplicationHostnameIndex, applicationHostnameIndexer); err != nil {
		return fmt.Errorf("index Application hostname: %w", err)
	}
	r.HostnameIndexed = true
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &paasv1beta1.Release{}, ReleaseApplicationIndex, releaseApplicationIndexer); err != nil {
		return fmt.Errorf("index Release applicationRef: %w", err)
	}
	r.ReleasesIndexed = true
	b := ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.Application{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.Service{}).
		Owns(&autoscalingv2.HorizontalPodAutoscaler{}).
		Watches(&paasv1beta1.Release{}, handler.EnqueueRequestsFromMapFunc(releaseToApplicationRequest)).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(podToApplicationRequest)).
		Watches(&paasv1beta1.Build{}, handler.EnqueueRequestsFromMapFunc(r.buildToApplicationRequests)).
		Watches(&paasv1beta1.Environment{}, handler.EnqueueRequestsFromMapFunc(
			environmentToRequests(r.Client, func() client.ObjectList { return &paasv1beta1.ApplicationList{} }))).
		Watches(&paasv1beta1.Application{}, handler.EnqueueRequestsFromMapFunc(r.hostnameClaimantToApplicationRequests), deletionsOnly)
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(TraefikIngressRouteGVK)
	b = b.Owns(route)
	if r.Config.FlaggerEnabled {
		canary := &unstructured.Unstructured{}
		canary.SetGroupVersionKind(FlaggerCanaryGVK)
		b = b.Owns(canary)
	}
	return b.WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
