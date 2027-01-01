package function

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
	"github.com/lon9/minerva/pkg/workloadid"
)

// requeueDeployConflict is how long to wait before retrying after a concurrent
// write to the Function.
const requeueDeployConflict = 2 * time.Second

const (
	eventFunctionFailed = "function.failed"
	// maxDeployFailureMessageBytes bounds the Build's free-text failure message
	// copied into the event, which platformevents drops rather than resends when
	// oversized.
	maxDeployFailureMessageBytes = 512
)

// versionNameForBuild derives the FunctionVersion id from the Build, so the
// version of a Build is unique by construction: a repeat or a concurrent
// reconcile gets AlreadyExists instead of a second version.
func versionNameForBuild(buildName string) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	sum := sha256.Sum256([]byte(buildName))
	suffix := make([]byte, 10)
	for i := range suffix {
		suffix[i] = alphabet[int(sum[i])%len(alphabet)]
	}
	return string(workloadid.FunctionVersion) + "-" + string(suffix)
}

// Deployer finishes the rollout DeployFunction started: when the Build it left
// the intent on has succeeded, it creates the FunctionVersion and activates it.
type Deployer struct {
	client        client.Client
	notifications platformevents.Recorder
}

// DeployerOption customises a Deployer.
type DeployerOption func(*Deployer)

// WithDeployNotifier reports a failed DeployFunction Build to the project as a
// function.failed event. Without it the failure is only visible on the Build.
func WithDeployNotifier(r platformevents.Recorder) DeployerOption {
	return func(d *Deployer) { d.notifications = r }
}

// NewDeployer wires a Deployer over a Kubernetes client.
func NewDeployer(c client.Client, opts ...DeployerOption) *Deployer {
	d := &Deployer{client: c, notifications: platformevents.Discard}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// DeployFromBuild does nothing unless the Build exists, was started by
// DeployFunction, has succeeded and has not been rolled out yet. Every step is
// idempotent, and the Build is marked last, so an interrupted attempt is simply
// redone. A Build that fails is reported once and creates no version; a Build
// whose Function is gone is left alone.
func (d *Deployer) DeployFromBuild(ctx context.Context, key types.NamespacedName) error {
	var b paasv1beta1.Build
	if err := d.client.Get(ctx, key, &b); err != nil {
		return ignoreNotFound(err, "get build "+key.String())
	}
	if b.Annotations[paasv1beta1.AnnotationBuildFunctionDeployed] != "" {
		return nil
	}
	// A cancelled Build never yields an image either, so the deploy ends like a failed one.
	if b.Status.Phase == paasv1beta1.BuildPhaseFailed || b.Status.Phase == paasv1beta1.BuildPhaseCancelled {
		return d.reportFailure(ctx, &b)
	}
	if b.Status.Phase != paasv1beta1.BuildPhaseSucceeded {
		return nil
	}
	intent, ok, err := ParseDeployIntent(b.Annotations)
	if err != nil || !ok {
		return err
	}
	var fn paasv1beta1.Function
	if err := d.client.Get(ctx, types.NamespacedName{Namespace: b.Namespace, Name: intent.FunctionID}, &fn); err != nil {
		return ignoreNotFound(err, "get function "+intent.FunctionID)
	}
	versionName, err := d.ensureVersion(ctx, &b, &fn, intent)
	if err != nil {
		return err
	}
	if err := d.activate(ctx, &fn, &b, versionName); err != nil {
		return err
	}
	return d.markDeployed(ctx, &b, versionName)
}

// reportFailure tells the Function's project that a DeployFunction Build failed.
// The Build is marked before the event is sent, so a crash in between loses the
// notification rather than repeating it.
func (d *Deployer) reportFailure(ctx context.Context, b *paasv1beta1.Build) error {
	if b.Annotations[paasv1beta1.AnnotationBuildFunctionDeployFailed] != "" {
		return nil
	}
	intent, ok, err := ParseDeployIntent(b.Annotations)
	if err != nil || !ok {
		return err
	}
	var fn paasv1beta1.Function
	if err := d.client.Get(ctx, types.NamespacedName{Namespace: b.Namespace, Name: intent.FunctionID}, &fn); err != nil {
		return ignoreNotFound(err, "get function "+intent.FunctionID)
	}
	patch := client.MergeFrom(b.DeepCopy())
	b.Annotations[paasv1beta1.AnnotationBuildFunctionDeployFailed] = "true"
	if err := d.client.Patch(ctx, b, patch); err != nil {
		return fmt.Errorf("function: record failure on build %s: %w", b.Name, err)
	}
	reason, message := "BuildFailed", ""
	for _, c := range b.Status.Conditions {
		if c.Type == paasv1beta1.ConditionBuildSucceeded {
			reason, message = c.Reason, c.Message
		}
	}
	payload, err := json.Marshal(map[string]string{
		"function_id": fn.Name, "build_id": b.Name, "reason": reason, "message": truncateMessage(message, maxDeployFailureMessageBytes),
	})
	if err != nil {
		return nil
	}
	d.notifications.Record(ctx, platformevents.Event{
		EventType: eventFunctionFailed,
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityError,
		ProjectID: fn.Labels[paasv1beta1.LabelProjectID],
		Payload:   string(payload),
	})
	return nil
}

// truncateMessage cuts s to at most max bytes without splitting a rune.
func truncateMessage(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// ensureVersion creates the Build's FunctionVersion unless an interrupted
// earlier attempt already did.
func (d *Deployer) ensureVersion(ctx context.Context, b *paasv1beta1.Build, fn *paasv1beta1.Function, intent DeployIntent) (string, error) {
	name := versionNameForBuild(b.Name)
	v := newFunctionVersion(name, fn, CreateVersionInput{
		ProjectID: fn.Labels[paasv1beta1.LabelProjectID], EnvironmentID: fn.Labels[paasv1beta1.LabelEnvironmentID],
		FunctionID: fn.Name, BuildID: b.Name, EntryPoint: intent.EntryPoint, Container: intent.Container, ConfigRef: intent.ConfigRef,
	})
	err := d.client.Create(ctx, v)
	if apierrors.IsAlreadyExists(err) {
		return name, nil
	}
	if err != nil {
		return "", fmt.Errorf("function: create version %s for build %s: %w", name, b.Name, err)
	}
	if err := confirmBuildStillExists(ctx, d.client, v); err != nil {
		return "", err
	}
	return name, nil
}

// activate points fn at versionName unless it already is, or unless the active
// version was built from a newer Build than b (b finished late, and activating
// it would roll the Function back to older code).
func (d *Deployer) activate(ctx context.Context, fn *paasv1beta1.Function, b *paasv1beta1.Build, versionName string) error {
	if fn.Spec.ActiveVersionRef == versionName {
		return nil
	}
	superseded, err := d.activeVersionIsFromNewerBuild(ctx, fn, b)
	if err != nil || superseded {
		return err
	}
	patch := client.MergeFrom(fn.DeepCopy())
	fn.Spec.ActiveVersionRef = versionName
	if err := d.client.Patch(ctx, fn, patch); err != nil {
		return fmt.Errorf("function: activate version %s of function %s: %w", versionName, fn.Name, err)
	}
	return nil
}

// activeVersionIsFromNewerBuild reports whether fn's active version came from a
// Build created after b. A missing active version or Build (garbage collected)
// means there is nothing newer to protect.
func (d *Deployer) activeVersionIsFromNewerBuild(ctx context.Context, fn *paasv1beta1.Function, b *paasv1beta1.Build) (bool, error) {
	if fn.Spec.ActiveVersionRef == "" {
		return false, nil
	}
	var active paasv1beta1.FunctionVersion
	if err := d.client.Get(ctx, types.NamespacedName{Namespace: fn.Namespace, Name: fn.Spec.ActiveVersionRef}, &active); err != nil {
		return false, ignoreNotFound(err, "get active version "+fn.Spec.ActiveVersionRef)
	}
	var activeBuild paasv1beta1.Build
	if err := d.client.Get(ctx, types.NamespacedName{Namespace: fn.Namespace, Name: active.Spec.BuildRef}, &activeBuild); err != nil {
		return false, ignoreNotFound(err, "get build "+active.Spec.BuildRef)
	}
	if !activeBuild.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return b.CreationTimestamp.Before(&activeBuild.CreationTimestamp), nil
	}
	return activeBuild.Name > b.Name, nil
}

func (d *Deployer) markDeployed(ctx context.Context, b *paasv1beta1.Build, versionName string) error {
	patch := client.MergeFrom(b.DeepCopy())
	b.Annotations[paasv1beta1.AnnotationBuildFunctionDeployed] = versionName
	if err := d.client.Patch(ctx, b, patch); err != nil {
		return fmt.Errorf("function: record version %s on build %s: %w", versionName, b.Name, err)
	}
	return nil
}

// ignoreNotFound turns a missing object into "nothing to do".
func ignoreNotFound(err error, what string) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return fmt.Errorf("function: %s: %w", what, err)
}

// DeployReconciler runs DeployFromBuild for every Build event; Builds it does
// not apply to are ignored cheaply. It runs inside build-controller.
type DeployReconciler struct {
	Deployer *Deployer
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
}

// Reconcile implements reconcile.Reconciler.
func (r *DeployReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	err := r.Deployer.DeployFromBuild(ctx, req.NamespacedName)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: requeueDeployConflict}, nil
	}
	return ctrl.Result{}, err
}

// SetupWithManager registers the reconciler on Builds under its own controller
// name, since BuildReconciler already owns the default one.
func (r *DeployReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("function-deploy").
		For(&paasv1beta1.Build{}).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
