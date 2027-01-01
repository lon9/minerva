package orchestrator

import (
	"context"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// record writes the observation onto the active Release, supersedes the
// Releases it replaced, updates the Application and notifies on the transition
// into Active or Failed. route is the backend published as status.route.
func (r *ApplicationReconciler) record(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release, obs rolloutObservation, route *paasv1beta1.WorkloadRoute) error {
	previous := rel.Status.Phase
	if err := r.setReleaseStatus(ctx, rel, obs); err != nil {
		return err
	}
	// Notified as soon as the phase is persisted: a retry of a later failed
	// write sees it already reached and would never notify (REL-009).
	if previous != obs.Phase && obs.terminal() {
		r.notify(ctx, app, rel, obs)
	}
	current := app.Status.CurrentReleaseRef
	if obs.Phase == paasv1beta1.ReleasePhaseRollingOut {
		if err := r.shareTrafficWithServing(ctx, app, rel, obs.Traffic); err != nil {
			return err
		}
	}
	if obs.Phase == paasv1beta1.ReleasePhaseActive {
		if err := r.supersedeOthers(ctx, app, rel); err != nil {
			return err
		}
		current = rel.Name
	}
	if err := r.setAppStatus(ctx, app, current, obs, route); err != nil {
		return err
	}
	return nil
}

// shareTrafficWithServing reports the traffic a rolling-out Release has not yet
// taken over on the Release still serving, so the two percentages add up to 100.
func (r *ApplicationReconciler) shareTrafficWithServing(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release, rolloutTraffic int32) error {
	servingName := app.Status.CurrentReleaseRef
	if servingName == "" || servingName == rel.Name {
		return nil
	}
	var serving paasv1beta1.Release
	if err := r.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: servingName}, &serving); err != nil {
		return client.IgnoreNotFound(err)
	}
	if serving.Status.Phase != paasv1beta1.ReleasePhaseActive {
		return nil
	}
	updated := serving.DeepCopy()
	updated.Status.TrafficPercentage = 100 - rolloutTraffic
	return r.updateReleaseStatus(ctx, &serving, updated)
}

func (r *ApplicationReconciler) setReleaseStatus(ctx context.Context, rel *paasv1beta1.Release, obs rolloutObservation) error {
	updated := rel.DeepCopy()
	now := metav1.NewTime(r.now())
	if obs.startsRollout {
		updated.Status.RolloutStartedAt = &now
	}
	if obs.Phase == paasv1beta1.ReleasePhaseRollingOut &&
		(rel.Status.Phase != paasv1beta1.ReleasePhaseRollingOut || rel.Status.ProgressingSince == nil) {
		updated.Status.ProgressingSince = &now
	}
	updated.Status.Phase = obs.Phase
	updated.Status.TrafficPercentage = obs.Traffic
	status := metav1.ConditionFalse
	if obs.Phase == paasv1beta1.ReleasePhaseActive {
		status = metav1.ConditionTrue
	}
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionReleaseReady, Status: status, Reason: obs.Reason, Message: obs.Message,
		ObservedGeneration: rel.Generation,
	}, r.now())
	return r.updateReleaseStatus(ctx, rel, updated)
}

func (r *ApplicationReconciler) updateReleaseStatus(ctx context.Context, old, updated *paasv1beta1.Release) error {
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

// supersedeOthers marks every other Release of the Application that was Active
// or rolling out as Superseded, now that rel is Active.
func (r *ApplicationReconciler) supersedeOthers(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release) error {
	releases, err := r.releasesOf(ctx, app)
	if err != nil {
		return err
	}
	for i := range releases {
		other := &releases[i]
		if other.Name == rel.Name {
			continue
		}
		if other.Status.Phase != paasv1beta1.ReleasePhaseActive && other.Status.Phase != paasv1beta1.ReleasePhaseRollingOut {
			continue
		}
		updated := other.DeepCopy()
		updated.Status.Phase = paasv1beta1.ReleasePhaseSuperseded
		updated.Status.TrafficPercentage = 0
		upsertCondition(&updated.Status.Conditions, metav1.Condition{
			Type: paasv1beta1.ConditionReleaseReady, Status: metav1.ConditionFalse, Reason: reasonReplaced,
			Message: "replaced by " + rel.Name, ObservedGeneration: other.Generation,
		}, r.now())
		if err := r.updateReleaseStatus(ctx, other, updated); err != nil {
			return err
		}
	}
	return nil
}

func (r *ApplicationReconciler) setNotReady(ctx context.Context, app *paasv1beta1.Application, reason, message string) error {
	return r.setAppStatus(ctx, app, app.Status.CurrentReleaseRef, rolloutObservation{Phase: paasv1beta1.ReleasePhasePending, Reason: reason, Message: message}, app.Status.Route)
}

func (r *ApplicationReconciler) setAppStatus(ctx context.Context, app *paasv1beta1.Application, currentRelease string, obs rolloutObservation, route *paasv1beta1.WorkloadRoute) error {
	updated := app.DeepCopy()
	updated.Status.ObservedGeneration = app.Generation
	updated.Status.CurrentReleaseRef = currentRelease
	updated.Status.ServiceAccountName = app.Name
	updated.Status.Hostname = ""
	if obs.Reason != reasonHostnameConflict {
		updated.Status.Hostname = r.hostnameOf(app)
	}
	updated.Status.Route = route
	updated.Status.ReadyReplicas = r.readyReplicas(ctx, app)
	ready := metav1.ConditionFalse
	if obs.Phase == paasv1beta1.ReleasePhaseActive {
		ready = metav1.ConditionTrue
	}
	now := r.now()
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionReady, Status: ready, Reason: obs.Reason, Message: obs.Message, ObservedGeneration: app.Generation,
	}, now)
	if app.Spec.Suspended {
		upsertCondition(&updated.Status.Conditions, metav1.Condition{
			Type: paasv1beta1.ConditionSuspended, Status: metav1.ConditionTrue, Reason: reasonSuspended, ObservedGeneration: app.Generation,
		}, now)
	} else {
		apimeta.RemoveStatusCondition(&updated.Status.Conditions, paasv1beta1.ConditionSuspended)
	}
	if obs.Phase == paasv1beta1.ReleasePhaseFailed {
		upsertCondition(&updated.Status.Conditions, metav1.Condition{
			Type: paasv1beta1.ConditionDegraded, Status: metav1.ConditionTrue, Reason: obs.Reason, Message: obs.Message, ObservedGeneration: app.Generation,
		}, now)
	} else {
		apimeta.RemoveStatusCondition(&updated.Status.Conditions, paasv1beta1.ConditionDegraded)
	}
	if equality.Semantic.DeepEqual(app.Status, updated.Status) {
		return nil
	}
	if err := r.Status().Update(ctx, updated); err != nil {
		return err
	}
	app.Status = updated.Status
	app.ResourceVersion = updated.ResourceVersion
	return nil
}

// readyReplicas counts the Pods actually serving: Flagger's primary Deployment
// when there is one, the Application's own Deployment otherwise.
func (r *ApplicationReconciler) readyReplicas(ctx context.Context, app *paasv1beta1.Application) int32 {
	for _, name := range []string{app.Name + "-primary", app.Name} {
		var d appsv1.Deployment
		if err := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: name}, &d); err == nil {
			return d.Status.ReadyReplicas
		}
	}
	return 0
}

// upsertCondition replaces the condition of the same type when anything about
// it changed, stamping LastTransitionTime with now - including when only the
// reason changed, which apimeta.SetStatusCondition would not restamp. The stale
// Canary guard depends on that timestamp.
func upsertCondition(conds *[]metav1.Condition, c metav1.Condition, now time.Time) {
	if old := apimeta.FindStatusCondition(*conds, c.Type); old != nil &&
		old.Status == c.Status && old.Reason == c.Reason && old.Message == c.Message && old.ObservedGeneration == c.ObservedGeneration {
		return
	}
	c.LastTransitionTime = metav1.NewTime(now)
	apimeta.RemoveStatusCondition(conds, c.Type)
	*conds = append(*conds, c)
}
