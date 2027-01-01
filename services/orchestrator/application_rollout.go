package orchestrator

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Reasons the Release's Ready condition (and the Application's) carry.
const (
	// reasonRolloutStarted: the pod template was switched while a Canary already
	// existed, so Flagger's status may still describe the previous rollout.
	reasonRolloutStarted = "RolloutStarted"
	// reasonDeploying: the workload is being created or rolled out and any
	// terminal status is trustworthy (no earlier Canary run to be confused with).
	reasonDeploying        = "Deploying"
	reasonRollingOut       = "RollingOut"
	reasonRolloutSucceeded = "RolloutSucceeded"
	reasonAnalysisFailed   = "AnalysisFailed"
	reasonProgressDeadline = "ProgressDeadlineExceeded"
	reasonRolloutStalled   = "RolloutStalled"
	reasonReplaced         = "Replaced"

	// canaryDetectionGrace is how long a terminal Canary phase is distrusted
	// after the template switch: Flagger notices a new revision only on its next
	// tick (analysis interval), so until then it still reports the last result.
	canaryDetectionGrace = 90 * time.Second

	// primaryReadyPoll is how often an Application waiting for Flagger's primary
	// Pods is re-checked: the primary is owned by the Canary, so its readiness
	// raises no event for the Application.
	primaryReadyPoll = 5 * time.Second
)

// rolloutObservation is the Orchestrator's view of the active Release's rollout,
// mapped from Flagger's Canary status or the Deployment's status. Phase is one
// of RollingOut, Active or Failed.
type rolloutObservation struct {
	Phase   paasv1beta1.ReleasePhase
	Traffic int32
	Reason  string
	Message string
	// startsRollout stamps the Release with the start of a new canary rollout.
	startsRollout bool
}

func (o rolloutObservation) terminal() bool {
	return o.Phase == paasv1beta1.ReleasePhaseActive || o.Phase == paasv1beta1.ReleasePhaseFailed
}

// observeCanary maps a Flagger Canary's status.phase/canaryWeight (ADR-0071).
// ok is false for phases that say nothing about the rollout (Terminating,
// Terminated, empty), in which case the caller keeps its current view.
func observeCanary(c *unstructured.Unstructured) (rolloutObservation, bool) {
	phase, _, _ := unstructuredString(c, "status", "phase")
	weight, _, _ := unstructuredInt(c, "status", "canaryWeight")
	switch phase {
	case "Initializing", "Waiting":
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Reason: reasonRollingOut}, true
	case "Progressing":
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Traffic: clampPercent(weight), Reason: reasonRollingOut}, true
	case "Promoting":
		// Traffic still splits at the last step weight while the template is
		// copied to the primary.
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Traffic: clampPercent(weight), Reason: reasonRollingOut}, true
	case "Finalising":
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Traffic: 100, Reason: reasonRollingOut}, true
	case "Initialized", "Succeeded":
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseActive, Traffic: 100, Reason: reasonRolloutSucceeded}, true
	case "Failed":
		// Back on the template the primary runs, Flagger starts nothing and
		// stays Failed: that failure belongs to the rollout that was undone.
		applied, _, _ := unstructuredString(c, "status", "lastAppliedSpec")
		promoted, _, _ := unstructuredString(c, "status", "lastPromotedSpec")
		if applied != "" && applied == promoted {
			return rolloutObservation{Phase: paasv1beta1.ReleasePhaseActive, Traffic: 100, Reason: reasonRolloutSucceeded}, true
		}
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseFailed, Reason: reasonAnalysisFailed, Message: canaryFailureMessage(c)}, true
	}
	return rolloutObservation{}, false
}

func canaryFailureMessage(c *unstructured.Unstructured) string {
	conds, _, _ := unstructuredSlice(c, "status", "conditions")
	for _, raw := range conds {
		cond, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if msg, _ := cond["message"].(string); msg != "" {
			return msg
		}
	}
	return ""
}

func clampPercent(v int64) int32 {
	switch {
	case v < 0:
		return 0
	case v > 100:
		return 100
	}
	return int32(v)
}

// observeDeployment maps a plain RollingUpdate Deployment's status.
func observeDeployment(d *appsv1.Deployment) rolloutObservation {
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse && c.Reason == reasonProgressDeadline {
			return rolloutObservation{Phase: paasv1beta1.ReleasePhaseFailed, Reason: reasonProgressDeadline, Message: c.Message}
		}
	}
	if d.Status.ObservedGeneration < d.Generation {
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Reason: reasonRollingOut}
	}
	if d.Status.UpdatedReplicas >= want && d.Status.AvailableReplicas >= want && d.Status.Replicas <= want {
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseActive, Traffic: 100, Reason: reasonRolloutSucceeded}
	}
	traffic := int32(0)
	if want > 0 {
		traffic = clampPercent(int64(d.Status.UpdatedReplicas) * 100 / int64(want))
	}
	return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Traffic: traffic, Reason: reasonRollingOut}
}

// guardStaleCanary holds back a terminal observation that belongs to an
// earlier rollout: Flagger still reports the previous Succeeded/Failed until it
// acts on the new template, and believing it would mark the new Release Active
// (and send a "deployed" notification) before a single Pod has been replaced.
// canaryMoved is the Canary's status.lastTransitionTime: one older than
// startedAt is never believed, however long Flagger stays away
// (guardStalledCanary then fails the Release). A Canary without that time is
// held only while nothing but the start (reason) has been recorded, for the
// detection grace.
func guardStaleCanary(startedAt *metav1.Time, reason string, canaryMoved time.Time, obs rolloutObservation, now time.Time) rolloutObservation {
	if !obs.terminal() || startedAt == nil {
		return obs
	}
	// The API server keeps both times in whole seconds.
	since := startedAt.Rfc3339Copy().Time
	switch {
	case !canaryMoved.IsZero():
		if !canaryMoved.Before(since) {
			return obs
		}
	case reason != reasonRolloutStarted || now.Sub(startedAt.Time) >= canaryDetectionGrace:
		return obs
	}
	return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Reason: reasonRolloutStarted}
}

// DefaultCanaryStallTimeout is how long a canary may go without moving before
// its Release fails. Flagger updates the Canary on every analysis step, every
// canaryInterval, so this is only reached when nothing drives it.
const DefaultCanaryStallTimeout = 30 * time.Minute

// guardStalledCanary fails a canary rollout that has stopped moving, so that a
// Flagger that is down does not leave it rolling out for ever (ARCH-L16).
// since is when the Release started progressing and canaryMoved the Canary's
// status.lastTransitionTime; either may be zero. The traffic split is left as
// it is, and a Canary that moves again is believed. A diagnosis of the
// workload keeps its reason: it says more than the stall does.
func guardStalledCanary(since *metav1.Time, canaryMoved time.Time, obs rolloutObservation, now time.Time, timeout time.Duration) rolloutObservation {
	if obs.Phase != paasv1beta1.ReleasePhaseRollingOut || since == nil {
		return obs
	}
	last := since.Time
	if canaryMoved.After(last) {
		last = canaryMoved
	}
	if now.Sub(last) < timeout {
		return obs
	}
	stalled := fmt.Sprintf("the canary has not moved for %s; check that Flagger is running", timeout)
	switch obs.Reason {
	case "", reasonRollingOut, reasonRolloutStarted, reasonDeploying, reasonRolloutStalled:
		obs.Reason, obs.Message = reasonRolloutStalled, stalled
	default:
		obs.Message += " (" + stalled + ")"
	}
	obs.Phase = paasv1beta1.ReleasePhaseFailed
	return obs
}

// canaryMovedAt returns the Canary's status.lastTransitionTime, or zero.
func (r *ApplicationReconciler) canaryMovedAt(ctx context.Context, app *paasv1beta1.Application) (time.Time, error) {
	canary, err := r.getCanary(ctx, app)
	if err != nil || canary == nil {
		return time.Time{}, err
	}
	raw, _, _ := unstructuredString(canary, "status", "lastTransitionTime")
	moved, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, nil
	}
	return moved, nil
}

// configRevision returns the ConfigRevision the Release pins, or nil when it
// pins none.
func (r *ApplicationReconciler) configRevision(ctx context.Context, rel *paasv1beta1.Release) (*paasv1beta1.ConfigRevision, error) {
	return getConfigRevision(ctx, r.Client, rel.Namespace, rel.Spec.ConfigRef)
}

// getConfigRevision reads the named ConfigRevision; an empty name pins none.
func getConfigRevision(ctx context.Context, c client.Reader, namespace, name string) (*paasv1beta1.ConfigRevision, error) {
	if name == "" {
		return nil, nil
	}
	var cfg paasv1beta1.ConfigRevision
	if err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (r *ApplicationReconciler) rollout(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release, image string) (ctrl.Result, error) {
	canaryMode := rel.Spec.RolloutStrategy.Type == paasv1beta1.RolloutCanary
	var existingCanary *unstructured.Unstructured
	if r.Config.FlaggerEnabled {
		var err error
		if existingCanary, err = r.getCanary(ctx, app); err != nil {
			return ctrl.Result{}, err
		}
	}
	if msg := containerFitsKind(app, rel); msg != "" {
		return r.fail(ctx, app, rel, reasonInvalidContainer, msg)
	}
	switch {
	case canaryMode && isWorker(app):
		return r.fail(ctx, app, rel, reasonWorkerStrategyUnsupported, "a worker Application can only be rolled out with RollingUpdate")
	case canaryMode && len(app.Spec.Volumes) > 0:
		return r.fail(ctx, app, rel, reasonVolumeStrategyUnsupported, "an Application with a Volume cannot be rolled out as a Canary: a ReadWriteOnce Volume has one holder")
	case canaryMode && !r.Config.FlaggerEnabled:
		return r.fail(ctx, app, rel, reasonCanaryUnavailable, "Canary rollouts need Flagger, which is not enabled in this cluster")
	case !canaryMode && existingCanary != nil:
		return r.fail(ctx, app, rel, reasonStrategyChangeUnsupported,
			"an Application that has run a Canary Release cannot switch to RollingUpdate yet")
	}

	resuming := !app.Spec.Suspended && isCanarySuspended(existingCanary)
	if resuming {
		// Bring the primary back before Flagger is un-suspended (spike plan item 9).
		if err := r.scalePrimary(ctx, app, baseReplicas(app)); err != nil {
			return ctrl.Result{}, err
		}
	}
	cfg, err := r.configRevision(ctx, rel)
	if apierrors.IsNotFound(err) {
		return r.fail(ctx, app, rel, reasonConfigNotFound,
			fmt.Sprintf("ConfigRevision %q referenced by the Release does not exist", rel.Spec.ConfigRef))
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	phase := rel.Status.Phase
	starting := phase == "" || phase == paasv1beta1.ReleasePhasePending || phase == paasv1beta1.ReleasePhaseSuperseded
	if err := r.applyHPA(ctx, app); err != nil {
		return ctrl.Result{}, err
	}
	desiredDeployment := buildDeployment(app, rel, image, r.Config.WorkloadIdentityAudience, r.Config.GatewayURL, cfg)
	templateChanged, err := r.templateChanged(ctx, desiredDeployment)
	if err != nil {
		return ctrl.Result{}, err
	}
	// Going back to the Release still served, after the one that replaced it
	// failed, is a rollback too: it is Active, not Superseded.
	switchedBack := false
	if canaryMode {
		serving := phase == paasv1beta1.ReleasePhaseActive && app.Status.CurrentReleaseRef == rel.Name
		if serving && templateChanged {
			if switchedBack, err = r.runsAnotherRelease(ctx, app, rel); err != nil {
				return ctrl.Result{}, err
			}
		}
		skip := phase == paasv1beta1.ReleasePhaseSuperseded || resuming || switchedBack ||
			(existingCanary != nil && existingCanary.GetAnnotations()[annotationSkipAnalysisRelease] == rel.Name &&
				(phase != paasv1beta1.ReleasePhaseActive || serving))
		canary, err := buildCanary(app, rel, skip)
		if err != nil {
			return r.fail(ctx, app, rel, reasonInvalidAnalysisProfile, err.Error())
		}
		if skip {
			canary.SetAnnotations(map[string]string{annotationSkipAnalysisRelease: rel.Name})
		}
		if err := r.applyCanary(ctx, canary); err != nil {
			return ctrl.Result{}, err
		}
		if app.Spec.Suspended {
			if err := r.scalePrimary(ctx, app, 0); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	if err := r.ensureDeployment(ctx, desiredDeployment, canaryMode); err != nil {
		return ctrl.Result{}, err
	}
	route := app.Status.Route
	if isWorker(app) {
		// ADR-0177: only a worker that declares a port gets a (ClusterIP) Service.
		if err := r.applyWorkerService(ctx, app, rel); err != nil {
			return ctrl.Result{}, err
		}
	} else {
		if !canaryMode {
			if err := r.ensureService(ctx, buildService(app, rel)); err != nil {
				return ctrl.Result{}, err
			}
		}
		published, err := r.ensurePublicRoute(ctx, app, canaryMode, rel.Spec.Container.Port)
		if err != nil {
			return ctrl.Result{}, err
		}
		if !published {
			return ctrl.Result{}, r.record(ctx, app, rel, rolloutObservation{
				Phase: paasv1beta1.ReleasePhasePending, Reason: reasonAuthUnavailable,
				Message: "IAM access needs workload-auth, which this Orchestrator is not configured with",
			}, nil)
		}
		route = routeFor(app, canaryMode, rel.Spec.Container.Port)
	}

	if app.Spec.Suspended {
		// The pod template already follows the active Release; nothing rolls out
		// until the Application is resumed (ADR-0086).
		return ctrl.Result{}, r.record(ctx, app, rel, rolloutObservation{
			Phase: paasv1beta1.ReleasePhasePending, Reason: reasonSuspended, Message: "the Application is suspended",
		}, route)
	}
	if starting {
		reason := reasonDeploying
		res := ctrl.Result{}
		if canaryMode && existingCanary != nil {
			if templateChanged {
				reason = reasonRolloutStarted
				res.RequeueAfter = canaryDetectionGrace + time.Second
			} else {
				// A resume: Flagger starts nothing, the primary's Pods are what we wait for.
				res.RequeueAfter = primaryReadyPoll
			}
		}
		return res, r.record(ctx, app, rel, rolloutObservation{
			Phase: paasv1beta1.ReleasePhaseRollingOut, Reason: reason,
			// Anything but the Release last served is a new rollout; resuming
			// that one is not, and Flagger will not move for it.
			startsRollout: canaryMode && (rel.Status.RolloutStartedAt == nil || app.Status.CurrentReleaseRef != rel.Name),
		}, route)
	}

	obs, err := r.observe(ctx, app, canaryMode)
	if err != nil {
		return ctrl.Result{}, err
	}
	res := ctrl.Result{}
	var canaryMoved time.Time
	flaggerFinished, obsStartsRollout, assumedActive := false, false, false
	if canaryMode {
		var err error
		if canaryMoved, err = r.canaryMovedAt(ctx, app); err != nil {
			return ctrl.Result{}, err
		}
		// A rollback to the Release still Active rewrites the template: what
		// the Canary reported before that is about the Release rolled back from.
		started := rel.Status.RolloutStartedAt
		reapplied := phase == paasv1beta1.ReleasePhaseActive && templateChanged
		if reapplied {
			started = new(metav1.NewTime(r.now()))
		}
		reason := ""
		if ready := apimeta.FindStatusCondition(rel.Status.Conditions, paasv1beta1.ConditionReleaseReady); ready != nil {
			reason = ready.Reason
		}
		guarded := guardStaleCanary(started, reason, canaryMoved, obs, r.now())
		if guarded.Phase != obs.Phase {
			res.RequeueAfter = readinessRecheck
			if left := canaryDetectionGrace - r.now().Sub(started.Time); left > 0 {
				res.RequeueAfter = left + time.Second
			}
		}
		// An Active Release that is still the one served stays so: the
		// primary has not been given anything else. Until Flagger records a
		// rollback to it, a Failed it reports is about the Release left behind.
		rolledBack := switchedBack ||
			(existingCanary != nil && existingCanary.GetAnnotations()[annotationSkipAnalysisRelease] == rel.Name)
		stale := guarded.Phase != obs.Phase || (rolledBack && obs.Phase == paasv1beta1.ReleasePhaseFailed)
		if stale && phase == paasv1beta1.ReleasePhaseActive && app.Status.CurrentReleaseRef == rel.Name {
			guarded = rolloutObservation{Phase: paasv1beta1.ReleasePhaseActive, Traffic: 100, Reason: reasonRolloutSucceeded}
			res.RequeueAfter = 0
			assumedActive = true
		}
		obs = guarded
		obsStartsRollout = reapplied
		// Waiting for the primary after Flagger finished is not a stalled canary.
		flaggerFinished = obs.terminal()
		held, err := r.holdUntilPrimaryReady(ctx, app, obs)
		if err != nil {
			return ctrl.Result{}, err
		}
		if held.Phase != obs.Phase {
			res.RequeueAfter = primaryReadyPoll
		}
		obs = held
		// Flagger has not run an assumed Active yet, so it keeps skipAnalysis.
		if !assumedActive {
			if err := r.clearSkipAnalysis(ctx, app, rel, obs); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	if obs, err = r.diagnose(ctx, app, rel, obs); err != nil {
		return ctrl.Result{}, err
	}
	if canaryMode && !flaggerFinished {
		// The clock of an Active Release starts when it is recorded as rolling
		// out again, not when it was first rolled out.
		since := rel.Status.ProgressingSince
		if phase == paasv1beta1.ReleasePhaseActive {
			since = nil
		}
		obs = guardStalledCanary(since, canaryMoved, obs, r.now(), r.Config.canaryStallTimeout())
	}
	if obs.Phase == paasv1beta1.ReleasePhaseRollingOut && res.RequeueAfter == 0 {
		// A readiness probe that keeps failing changes no watched object.
		res.RequeueAfter = readinessRecheck
	}
	obs.startsRollout = obsStartsRollout
	return res, r.record(ctx, app, rel, obs, route)
}

func (r *ApplicationReconciler) observe(ctx context.Context, app *paasv1beta1.Application, canaryMode bool) (rolloutObservation, error) {
	if canaryMode {
		canary, err := r.getCanary(ctx, app)
		if err != nil {
			return rolloutObservation{}, err
		}
		if canary != nil {
			if obs, ok := observeCanary(canary); ok {
				return obs, nil
			}
		}
		return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Reason: reasonRollingOut}, nil
	}
	var d appsv1.Deployment
	if err := r.Get(ctx, client.ObjectKeyFromObject(app), &d); err != nil {
		return rolloutObservation{}, err
	}
	return observeDeployment(&d), nil
}

// templateChanged reports whether applying desired would change the live pod
// template, i.e. whether Flagger is about to start a new rollout. A missing
// Deployment counts as changed.
func (r *ApplicationReconciler) templateChanged(ctx context.Context, desired *appsv1.Deployment) (bool, error) {
	var existing appsv1.Deployment
	err := r.Get(ctx, client.ObjectKeyFromObject(desired), &existing)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	stored := existing.Annotations[annotationDesiredHash]
	running, suspended := deploymentHashes(desired)
	return stored != running && stored != suspended, nil
}

// runsAnotherRelease reports whether app's Deployment currently carries the pod
// template of a Release other than rel.
func (r *ApplicationReconciler) runsAnotherRelease(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release) (bool, error) {
	var d appsv1.Deployment
	err := r.Get(ctx, client.ObjectKeyFromObject(app), &d)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	running := d.Spec.Template.Labels[paasv1beta1.LabelReleaseID]
	return running != "" && running != rel.Name, nil
}

// holdUntilPrimaryReady keeps a Canary that reports Active as RollingOut while
// Flagger's primary has no ready Pod. After a resume the template is unchanged,
// so Flagger reports its old Succeeded straight away; the primary being scaled
// back up is the only signal that the Application is not serving yet.
func (r *ApplicationReconciler) holdUntilPrimaryReady(ctx context.Context, app *paasv1beta1.Application, obs rolloutObservation) (rolloutObservation, error) {
	if obs.Phase != paasv1beta1.ReleasePhaseActive {
		return obs, nil
	}
	var primary appsv1.Deployment
	err := r.Get(ctx, types.NamespacedName{Namespace: app.Namespace, Name: app.Name + "-primary"}, &primary)
	if apierrors.IsNotFound(err) {
		return obs, nil
	}
	if err != nil {
		return obs, err
	}
	if (primary.Spec.Replicas != nil && *primary.Spec.Replicas == 0) || primary.Status.AvailableReplicas > 0 {
		return obs, nil
	}
	return rolloutObservation{Phase: paasv1beta1.ReleasePhaseRollingOut, Reason: reasonRollingOut}, nil
}

// clearSkipAnalysis switches a Canary's skipAnalysis back off once the Release
// it was granted to is Active.
func (r *ApplicationReconciler) clearSkipAnalysis(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release, obs rolloutObservation) error {
	if obs.Phase != paasv1beta1.ReleasePhaseActive {
		return nil
	}
	canary, err := r.getCanary(ctx, app)
	if err != nil || canary == nil || canary.GetAnnotations()[annotationSkipAnalysisRelease] != rel.Name {
		return err
	}
	fresh, err := buildCanary(app, rel, false)
	if err != nil {
		return err
	}
	return r.applyCanary(ctx, fresh)
}

// fail records a Release that can never roll out as configured.
func (r *ApplicationReconciler) fail(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release, reason, message string) (ctrl.Result, error) {
	return ctrl.Result{}, r.record(ctx, app, rel, rolloutObservation{Phase: paasv1beta1.ReleasePhaseFailed, Reason: reason, Message: message}, app.Status.Route)
}

func (r *ApplicationReconciler) getCanary(ctx context.Context, app *paasv1beta1.Application) (*unstructured.Unstructured, error) {
	c := &unstructured.Unstructured{}
	c.SetGroupVersionKind(FlaggerCanaryGVK)
	err := r.Get(ctx, client.ObjectKeyFromObject(app), c)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// containerFitsKind returns why rel's container cannot run as app's kind, or
// "" when it can. A web Application needs the port traffic is routed to. A
// worker may declare one internal TCP port (ADR-0177); without it a tcp probe
// has nothing to target, and an http probe is never allowed.
func containerFitsKind(app *paasv1beta1.Application, rel *paasv1beta1.Release) string {
	c := rel.Spec.Container
	if !isWorker(app) {
		if c.Port < 1 {
			return "a web Application's Release needs container.port"
		}
		return ""
	}
	for _, p := range []*paasv1beta1.ProbeSpec{c.ReadinessProbe, c.LivenessProbe} {
		switch {
		case p == nil, p.Type == paasv1beta1.ProbeExec:
		case p.Type == paasv1beta1.ProbeTCP && c.Port != 0:
		case p.Type == paasv1beta1.ProbeTCP:
			return "a worker Application's tcp probe needs container.port"
		default:
			return "a worker Application's probes must be of type exec or tcp"
		}
	}
	return ""
}
