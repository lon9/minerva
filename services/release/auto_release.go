package release

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/reconcileconc"
	"github.com/lon9/minerva/pkg/workloadid"
)

// annotationAutoReleased is set on a Build as the last step of its automatic
// release, after the Release exists and has been activated if it should be. A
// reconcile that finds it set has nothing left to do; one that does not redoes
// the steps, each of which is idempotent.
const annotationAutoReleased = "paas.dev/auto-release"

// requeueNamespaceNotReady is how long to wait for the Orchestrator to create
// the Environment's Namespace before trying again.
const requeueNamespaceNotReady = 10 * time.Second

// releaseNameForBuild derives the Release id from the Build, so the Release of a
// Build is unique by construction: a repeat or a concurrent reconcile gets
// AlreadyExists instead of a second Release.
func releaseNameForBuild(buildName string) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	sum := sha256.Sum256([]byte(buildName))
	suffix := make([]byte, 10)
	for i := range suffix {
		suffix[i] = alphabet[int(sum[i])%len(alphabet)]
	}
	return string(workloadid.Release) + "-" + string(suffix)
}

// ReleaseFromBuild turns a successful webhook-triggered Build into a Release
// (ADR-0084): the Application's active (else newest non-failed) Release is
// cloned with only buildRef replaced, and when the Environment has autoActivate
// the Application's activeReleaseRef follows it, unless a rollout is in
// progress (ErrRolloutInProgress; the caller retries). It returns (nil, nil)
// whenever there is nothing to do: the Build or Application is gone, the Build
// was not started by the webhook or has not succeeded, autoBuild is off, the
// Build was already released, or the Application has no Release to clone (the
// first Release is created by hand). It returns the Release it just created, or
// found left by an interrupted earlier attempt.
func (s *Service) ReleaseFromBuild(ctx context.Context, key types.NamespacedName) (*paasv1beta1.Release, error) {
	var b paasv1beta1.Build
	if err := s.client.Get(ctx, key, &b); err != nil {
		return nil, ignoreNotFound(err, "get build "+key.String())
	}
	if !wantsAutoRelease(&b) {
		return nil, nil
	}
	var app paasv1beta1.Application
	if err := s.client.Get(ctx, types.NamespacedName{Namespace: b.Namespace, Name: b.Spec.ApplicationRef}, &app); err != nil {
		return nil, ignoreNotFound(err, "get application "+b.Spec.ApplicationRef)
	}
	if app.Spec.AutoBuild == nil || !app.Spec.AutoBuild.Enabled {
		return nil, nil
	}
	template, err := s.releaseTemplate(ctx, &app)
	if err != nil || template == nil {
		return nil, err
	}
	var env paasv1beta1.Environment
	if err := s.client.Get(ctx, types.NamespacedName{Name: b.Namespace}, &env); err != nil {
		return nil, ignoreNotFound(err, "get environment "+b.Namespace)
	}
	created, err := s.autoRelease(ctx, &b, &app, &env, template)
	if err != nil {
		s.reportAutoRelease(ctx, &b, metav1.ConditionFalse, autoReleaseFailureReason(err), err.Error())
		return nil, err
	}
	s.reportAutoRelease(ctx, &b, metav1.ConditionTrue, "Released", "release "+created.Name)
	return created, nil
}

// autoRelease creates the Release for b, activates it when env auto-activates,
// and records it on the Build.
func (s *Service) autoRelease(ctx context.Context, b *paasv1beta1.Build, app *paasv1beta1.Application, env *paasv1beta1.Environment, template *paasv1beta1.Release) (*paasv1beta1.Release, error) {
	created, err := s.CreateRelease(ctx, CreateInput{
		ProjectID:       env.Spec.ProjectID,
		EnvironmentID:   env.Spec.EnvironmentID,
		ApplicationID:   app.Name,
		BuildID:         b.Name,
		Name:            releaseNameForBuild(b.Name),
		ConfigRef:       template.Spec.ConfigRef,
		Container:       *template.Spec.Container.DeepCopy(),
		RolloutStrategy: *template.Spec.RolloutStrategy.DeepCopy(),
	})
	if err != nil {
		return nil, fmt.Errorf("release: auto-release build %s: %w", b.Name, err)
	}
	if env.Spec.AutoActivate {
		if err := s.activateAuto(ctx, app, b, created.Name); err != nil {
			return nil, err
		}
	}
	if err := s.markAutoReleased(ctx, b, created.Name); err != nil {
		return nil, err
	}
	return created, nil
}

func autoReleaseFailureReason(err error) string {
	var notReady *NamespaceNotReadyError
	switch {
	case errors.As(err, &notReady):
		return "NamespaceNotReady"
	case errors.Is(err, ErrRolloutInProgress):
		return "RolloutInProgress"
	default:
		return "ReleaseFailed"
	}
}

// reportAutoRelease sets the AutoReleased condition on b. The condition is
// informational and the reconcile retries on its own, so a failed status write
// is only logged.
func (s *Service) reportAutoRelease(ctx context.Context, b *paasv1beta1.Build, status metav1.ConditionStatus, reason, message string) {
	// Conditions is a list, so the merge patch replaces all of it; the optimistic
	// lock keeps this from erasing a condition build-controller wrote meanwhile.
	patch := client.MergeFromWithOptions(b.DeepCopy(), client.MergeFromWithOptimisticLock{})
	apimeta.SetStatusCondition(&b.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionBuildAutoReleased, Status: status, Reason: reason, Message: message,
		ObservedGeneration: b.Generation,
	})
	if err := s.client.Status().Patch(ctx, b, patch); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "record AutoReleased condition", "build", b.Name)
	}
}

// activateAuto points app at releaseName unless it already is, or unless the
// active Release was built from a newer Build than b (b finished late, and
// activating it would roll the Application back to older code). It refuses
// while a rollout is in progress like the manual PromoteRelease path.
func (s *Service) activateAuto(ctx context.Context, app *paasv1beta1.Application, b *paasv1beta1.Build, releaseName string) error {
	if app.Spec.ActiveReleaseRef == releaseName {
		return nil
	}
	superseded, err := s.activeReleaseIsFromNewerBuild(ctx, app, b)
	if err != nil || superseded {
		return err
	}
	if err := s.checkNoRolloutInProgress(ctx, app); err != nil {
		return err
	}
	patch := client.MergeFrom(app.DeepCopy())
	app.Spec.ActiveReleaseRef = releaseName
	if err := s.client.Patch(ctx, app, patch); err != nil {
		return fmt.Errorf("release: activate auto-created release %s on application %s: %w", releaseName, app.Name, err)
	}
	return nil
}

// activeReleaseIsFromNewerBuild reports whether app's active Release was built
// from a Build created after b. A missing active Release or Build (deleted by
// TTL cleanup, say) means there is nothing newer to protect.
func (s *Service) activeReleaseIsFromNewerBuild(ctx context.Context, app *paasv1beta1.Application, b *paasv1beta1.Build) (bool, error) {
	if app.Spec.ActiveReleaseRef == "" {
		return false, nil
	}
	var active paasv1beta1.Release
	if err := s.client.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: app.Spec.ActiveReleaseRef}, &active); err != nil {
		return false, ignoreNotFound(err, "get active release "+app.Spec.ActiveReleaseRef)
	}
	var activeBuild paasv1beta1.Build
	if err := s.client.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: active.Spec.BuildRef}, &activeBuild); err != nil {
		return false, ignoreNotFound(err, "get build "+active.Spec.BuildRef)
	}
	if !activeBuild.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return b.CreationTimestamp.Before(&activeBuild.CreationTimestamp), nil
	}
	return activeBuild.Name > b.Name, nil
}

func wantsAutoRelease(b *paasv1beta1.Build) bool {
	return b.Spec.ApplicationRef != "" &&
		b.Annotations[paasv1beta1.AnnotationBuildTrigger] == paasv1beta1.BuildTriggerWebhook &&
		b.Annotations[annotationAutoReleased] == "" &&
		b.Status.Phase == paasv1beta1.BuildPhaseSucceeded
}

// releaseTemplate picks the Release to clone: the Application's active one, else
// its newest non-failed one (a Failed Release may carry the very config that
// failed). It returns nil when there is none.
func (s *Service) releaseTemplate(ctx context.Context, app *paasv1beta1.Application) (*paasv1beta1.Release, error) {
	var list paasv1beta1.ReleaseList
	if err := s.client.List(ctx, &list, client.InNamespace(app.Namespace),
		client.MatchingLabels{paasv1beta1.LabelApplicationID: app.Name}); err != nil {
		return nil, fmt.Errorf("release: list releases of application %s: %w", app.Name, err)
	}
	var newest *paasv1beta1.Release
	for i := range list.Items {
		r := &list.Items[i]
		if r.Name == app.Spec.ActiveReleaseRef {
			return r, nil
		}
		if r.Status.Phase == paasv1beta1.ReleasePhaseFailed {
			continue
		}
		if newest == nil || newer(r, newest) {
			newest = r
		}
	}
	return newest, nil
}

func newer(a, b *paasv1beta1.Release) bool {
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return b.CreationTimestamp.Before(&a.CreationTimestamp)
	}
	return a.Name > b.Name
}

func (s *Service) markAutoReleased(ctx context.Context, b *paasv1beta1.Build, releaseName string) error {
	patch := client.MergeFrom(b.DeepCopy())
	if b.Annotations == nil {
		b.Annotations = map[string]string{}
	}
	b.Annotations[annotationAutoReleased] = releaseName
	if err := s.client.Patch(ctx, b, patch); err != nil {
		return fmt.Errorf("release: record release %s on build %s: %w", releaseName, b.Name, err)
	}
	return nil
}

// ignoreNotFound turns a missing object into "nothing to do".
func ignoreNotFound(err error, what string) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return fmt.Errorf("release: %s: %w", what, err)
}

// AutoReleaseReconciler runs ReleaseFromBuild for every Build event; Builds it
// does not apply to are ignored cheaply. It runs inside build-controller.
type AutoReleaseReconciler struct {
	Service *Service
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
}

// Reconcile implements reconcile.Reconciler.
func (r *AutoReleaseReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	_, err := r.Service.ReleaseFromBuild(ctx, req.NamespacedName)
	if _, ok := errors.AsType[*NamespaceNotReadyError](err); ok {
		return ctrl.Result{RequeueAfter: requeueNamespaceNotReady}, nil
	}
	return ctrl.Result{}, err
}

// SetupWithManager registers the reconciler on Builds under its own controller
// name, since BuildReconciler already owns the default one.
func (r *AutoReleaseReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("auto-release").
		For(&paasv1beta1.Build{}).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
