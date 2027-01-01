package build

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/distribution/reference"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

const (
	reasonSucceeded         = "Succeeded"
	reasonCancelled         = "Cancelled"
	reasonSourceUnsupported = "SourceUnsupported"
	reasonPodInvalid        = "PodInvalid"
	reasonTimeout           = "Timeout"
	reasonBuildStepFailed   = "BuildStepFailed"
	reasonPushDigestMissing = "PushDigestMissing"

	reasonImageNotFound           = "ImageNotFound"
	reasonInvalidImage            = "InvalidImage"
	reasonImageRegistryNotAllowed = "ImageRegistryNotAllowed"
	reasonSharedImageNotPinned    = "SharedImageNotPinned"
	reasonPushNotGranted          = "PushNotGranted"
	reasonQuotaExceeded           = "QuotaExceeded"
	reasonPodCreated              = "PodCreated"

	// messageExceededQuota is the substring the quota admission plugin puts in
	// its Forbidden error.
	messageExceededQuota = "exceeded quota"

	podReasonDeadlineExceeded = "DeadlineExceeded"
)

var digestSuffix = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// BuildReconciler runs one Build Pod per git-sourced Build and mirrors the Pod's
// outcome into Build.status (ADR-0069/0070). It deletes only finished Builds
// past Config.UnreferencedTTL (ADR-0083); the pushed tag and the archived log
// are removed by the cleanup finalizer (build_finalizer.go).
type BuildReconciler struct {
	client.Client
	// APIReader reads without the informer cache for the pre-delete reference
	// check; nil falls back to Client.
	APIReader client.Reader
	Scheme    *runtime.Scheme
	Config    ReconcilerConfig

	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	// Admission stays correct with several workers: waiting Builds are ranked oldest first
	// and every worker computes the same ranking, so a younger Build never takes a slot an
	// older one is entitled to (TestBuildReconciler_ConcurrentReconcilesDoNotBothTakeTheLastSlot).
	MaxConcurrentReconciles int

	// PushTokens issues the per-Build push credential (ADR-0069). Nil leaves
	// the push container unauthenticated.
	PushTokens PushTokenIssuer

	// GitHubTokens mints the token of a github-app GitCredential (ADR-0121). Nil fails
	// such Builds with GitHubInstallationUnavailable.
	GitHubTokens GitHubTokenMinter

	// referenced spares the TTL recheck a listing per Build (build_ttl.go).
	referenced referencedBuilds

	// Sources presigns uploaded sources (ADR-0164); nil fails such Builds.
	Sources sourceDownloader
	// SourceFetchURL, when set, is where the Build Pod connects for an uploaded source instead of
	// the public S3 endpoint the URL is signed for.
	SourceFetchURL string

	// TagDeleter enables the cleanup finalizer that removes the tag a Build
	// pushed. Nil disables the finalizer, so nothing can get stuck deleting.
	TagDeleter TagDeleter
	// PodLogs and LogStore archive the Pod log once the Build is terminal
	// (build_logs.go). Both must be set; either nil leaves archiving off.
	PodLogs  PodLogReader
	LogStore LogStore
	// CleanupTimeout bounds failing cleanup; zero means DefaultCleanupTimeout.
	CleanupTimeout time.Duration
	// OnCleanupLeaked is called when cleanup timed out and the finalizer was
	// dropped (paas_build_cleanup_leaked_total).
	OnCleanupLeaked func()
	// OnBuildFinished is called once when a Build that ran reaches a terminal
	// phase, with the seconds between start and completion
	// (paas_build_seconds_total, ADR-0087). Builds that never ran report nothing.
	OnBuildFinished func(projectID string, seconds float64)
	// Notifications receives build.succeeded / build.failed once a Build
	// reaches a terminal phase (build_notify.go). Nil sends nothing.
	Notifications platformevents.Recorder
	// DigestResolver pins an existing_image tag to a digest (ADR-0088). Nil
	// records the reference as given.
	DigestResolver ImageDigestResolver
	// OwnDigestResolver does the same for images on the platform registry,
	// which needs a pull credential for the Build's project. Nil records those
	// references as given.
	OwnDigestResolver OwnImageDigestResolver
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// conflictRequeueDelay is how soon a Build is looked at again after a write
// lost an optimistic-locking race.
const conflictRequeueDelay = time.Second

// Reconcile drives one Build towards a terminal phase. A 409 Conflict means the
// cache handed out a stale Build; that resolves itself on the next read, so it
// requeues quietly instead of surfacing as a "Reconciler error".
func (r *BuildReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	res, err := r.reconcile(ctx, req)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: conflictRequeueDelay}, nil
	}
	return res, err
}

func (r *BuildReconciler) reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var b paasv1beta1.Build
	if err := r.Get(ctx, req.NamespacedName, &b); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !b.DeletionTimestamp.IsZero() {
		return r.finalize(ctx, &b)
	}
	// Before admission: a waiting Build the label does not mark is invisible to it.
	if err := r.syncActiveLabel(ctx, &b); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.ensureCleanupFinalizer(ctx, &b); err != nil {
		return ctrl.Result{}, err
	}
	if !isTerminal(b.Status.Phase) && b.Annotations[paasv1beta1.AnnotationBuildCancelRequested] == "true" {
		return ctrl.Result{}, r.cancel(ctx, &b)
	}
	if isTerminal(b.Status.Phase) {
		// Archive before expiry: the Pod (and its log) goes with the Build.
		if res, err := r.archiveLogs(ctx, &b); err != nil || res.RequeueAfter > 0 {
			return res, err
		}
		return r.expireFinishedBuild(ctx, &b)
	}

	if b.Spec.Source.Type == paasv1beta1.BuildSourceImage {
		return r.finishExistingImage(ctx, &b)
	}

	var pod corev1.Pod
	err := r.Get(ctx, client.ObjectKeyFromObject(&b), &pod)
	switch {
	case apierrors.IsNotFound(err):
		return r.startPod(ctx, &b)
	case err != nil:
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, r.syncFromPod(ctx, &b, &pod)
}

// startPod creates the Build Pod once a concurrency slot is free (ADR-0083);
// until then the Build stays Pending and is looked at again shortly.
func (r *BuildReconciler) startPod(ctx context.Context, b *paasv1beta1.Build) (ctrl.Result, error) {
	var podOptions []PodOption
	var cred *gitCredential
	if b.Spec.Source.Type == paasv1beta1.BuildSourceGit && b.Spec.Source.Git != nil {
		var err error
		cred, err = r.loadGitCredential(ctx, b)
		if unusable, ok := errors.AsType[*gitCredentialUnusable](err); ok {
			return ctrl.Result{}, r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, unusable.reason, unusable.message, "")
		}
		if err != nil {
			return ctrl.Result{}, err
		}
		if cred != nil {
			podOptions = append(podOptions, WithGitCredential(GitCredentialSecretName(b.Name), cred.credentialType))
		}
	}
	if b.Spec.Source.Type == paasv1beta1.BuildSourceTarball && r.Sources != nil {
		podOptions = append(podOptions, WithSourceSecret(SourceURLSecretName(b.Name)))
	}
	pod, err := NewPod(b, r.podConfig(), podOptions...)
	if err != nil {
		reason := reasonPodInvalid
		if errors.Is(err, ErrUnsupportedSource) {
			reason = reasonSourceUnsupported
		}
		return ctrl.Result{}, r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, reason, err.Error(), "")
	}
	ok, err := r.admitted(ctx, b)
	if err != nil {
		return ctrl.Result{}, err
	}
	if !ok {
		return ctrl.Result{RequeueAfter: queuedRecheckInterval}, r.setPhase(ctx, b, paasv1beta1.BuildPhasePending)
	}
	if err := controllerutil.SetControllerReference(b, pod, r.Scheme); err != nil {
		return ctrl.Result{}, fmt.Errorf("own build pod: %w", err)
	}
	if err := r.dropStalePushSecret(ctx, b); err != nil {
		return ctrl.Result{}, err
	}
	if cred != nil {
		// Mint only now, after the concurrency slot is won, so a queued Build does not
		// let its one-hour token run out while it waits.
		err := r.mintGitHubToken(ctx, b, cred)
		if unusable, ok := errors.AsType[*gitCredentialUnusable](err); ok {
			return ctrl.Result{}, r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, unusable.reason, unusable.message, "")
		}
		if err != nil {
			return ctrl.Result{}, err
		}
		if err := r.ensureGitCredentialSecret(ctx, b, cred); err != nil {
			return ctrl.Result{}, err
		}
	}
	if b.Spec.Source.Type == paasv1beta1.BuildSourceTarball {
		if err := r.ensureSourceURLSecret(ctx, b); err != nil {
			return ctrl.Result{}, err
		}
	}
	if b.Spec.Source.Type == paasv1beta1.BuildSourceInline {
		if err := r.ensureInlineSourceConfigMap(ctx, b); err != nil {
			return ctrl.Result{}, err
		}
	}
	err = r.Create(ctx, pod)
	switch {
	case isQuotaExceeded(err):
		// Not a failure: quota frees up as other workloads finish, so wait.
		return ctrl.Result{RequeueAfter: queuedRecheckInterval}, r.setPendingQuota(ctx, b, metav1.ConditionTrue, reasonQuotaExceeded, err.Error())
	case err != nil && !apierrors.IsAlreadyExists(err):
		return ctrl.Result{}, fmt.Errorf("create build pod: %w", err)
	}
	return ctrl.Result{}, r.setPendingQuota(ctx, b, metav1.ConditionFalse, reasonPodCreated, "build pod created")
}

func isQuotaExceeded(err error) bool {
	return apierrors.IsForbidden(err) && strings.Contains(err.Error(), messageExceededQuota)
}

// setPendingQuota keeps the Build Pending and records the QuotaExceeded
// condition, skipping the write when nothing changes. A False condition is only
// written once one was already recorded, so Builds that never hit quota carry none.
func (r *BuildReconciler) setPendingQuota(ctx context.Context, b *paasv1beta1.Build, status metav1.ConditionStatus, reason, message string) error {
	existing := apimeta.FindStatusCondition(b.Status.Conditions, paasv1beta1.ConditionBuildQuotaExceeded)
	if existing == nil && status == metav1.ConditionFalse {
		return r.setPhase(ctx, b, paasv1beta1.BuildPhasePending)
	}
	if b.Status.Phase == paasv1beta1.BuildPhasePending && existing != nil &&
		existing.Status == status && existing.Reason == reason && existing.Message == message {
		return nil
	}
	updated := b.DeepCopy()
	updated.Status.Phase = paasv1beta1.BuildPhasePending
	apimeta.SetStatusCondition(&updated.Status.Conditions, metav1.Condition{
		Type:               paasv1beta1.ConditionBuildQuotaExceeded,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: b.Generation,
	})
	return r.Status().Update(ctx, updated)
}

func (r *BuildReconciler) syncFromPod(ctx context.Context, b *paasv1beta1.Build, pod *corev1.Pod) error {
	if err := r.recordResolvedCommit(ctx, b, pod); err != nil {
		return err
	}
	if err := r.dropGitCredentialSecret(ctx, b, pod); err != nil {
		return err
	}
	if err := r.dropSourceURLSecret(ctx, b, pod); err != nil {
		return err
	}
	if err := r.dropInlineSourceConfigMap(ctx, b, pod); err != nil {
		return err
	}
	switch pod.Status.Phase {
	case corev1.PodRunning:
		if err := r.ensurePushCredentials(ctx, b, pod); err != nil {
			if errors.Is(err, ErrPushNotGranted) {
				// Permanent until someone binds the role: stop the push
				// container's wait instead of retrying until the deadline.
				if delErr := r.Delete(ctx, pod); delErr != nil && !apierrors.IsNotFound(delErr) {
					return fmt.Errorf("stop build pod: %w", delErr)
				}
				return r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, reasonPushNotGranted, err.Error(), "")
			}
			return err
		}
		return r.setPhase(ctx, b, paasv1beta1.BuildPhaseRunning)
	case corev1.PodSucceeded:
		ref, ok := r.pushedImageRef(b, pod)
		if !ok {
			return r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, reasonPushDigestMissing, "push step did not report an image digest for this build's repository", "")
		}
		return r.finish(ctx, b, paasv1beta1.BuildPhaseSucceeded, reasonSucceeded, "image built and pushed", ref)
	case corev1.PodFailed:
		reason, message := podFailure(pod)
		return r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, reason, message, "")
	default:
		if initStarted(pod) {
			return r.setPhase(ctx, b, paasv1beta1.BuildPhaseRunning)
		}
		return r.setPhase(ctx, b, paasv1beta1.BuildPhasePending)
	}
}

// initStarted reports whether any init container has run. Cloning and building
// happen there (build_pod.go), while the Pod itself still reads Pending.
func initStarted(pod *corev1.Pod) bool {
	return slices.ContainsFunc(pod.Status.InitContainerStatuses, func(s corev1.ContainerStatus) bool {
		return s.State.Running != nil || s.State.Terminated != nil
	})
}

// pushedImageRef reads the push container's termination message and accepts it
// only if it is exactly "<registry>/<project>/<repo>@sha256:<64 hex>" for this Build.
func (r *BuildReconciler) pushedImageRef(b *paasv1beta1.Build, pod *corev1.Pod) (string, bool) {
	prefix := fmt.Sprintf("%s/%s/%s@", r.Config.RegistryHost, b.Labels[paasv1beta1.LabelProjectID], b.Spec.Destination.Repository)
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name != containerPush || cs.State.Terminated == nil {
			continue
		}
		ref := strings.TrimSpace(cs.State.Terminated.Message)
		if rest, found := strings.CutPrefix(ref, prefix); found && digestSuffix.MatchString(rest) {
			return ref, true
		}
	}
	return "", false
}

// podFailure names why a failed Pod ended so the Build says which step broke.
func podFailure(pod *corev1.Pod) (reason, message string) {
	if pod.Status.Reason == podReasonDeadlineExceeded {
		return reasonTimeout, "build exceeded its time limit"
	}
	statuses := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...), pod.Status.ContainerStatuses...)
	for _, cs := range statuses {
		if t := cs.State.Terminated; t != nil && t.ExitCode != 0 {
			return reasonBuildStepFailed, fmt.Sprintf("step %q failed: exit code %d (%s)", cs.Name, t.ExitCode, t.Reason)
		}
	}
	return reasonBuildStepFailed, "build pod failed"
}

// setPhase records a non-terminal phase, skipping the write when nothing changes.
func (r *BuildReconciler) setPhase(ctx context.Context, b *paasv1beta1.Build, phase paasv1beta1.BuildPhase) error {
	if b.Status.Phase == phase {
		return nil
	}
	updated := b.DeepCopy()
	updated.Status.Phase = phase
	if phase == paasv1beta1.BuildPhaseRunning && updated.Status.StartTime == nil {
		now := metav1.Now()
		updated.Status.StartTime = &now
	}
	return r.Status().Update(ctx, updated)
}

// finish moves the Build to a terminal phase with its condition and result.
func (r *BuildReconciler) finish(ctx context.Context, b *paasv1beta1.Build, phase paasv1beta1.BuildPhase, reason, message, imageRef string) error {
	now := metav1.NewTime(r.now())
	updated := b.DeepCopy()
	updated.Status.Phase = phase
	updated.Status.ImageRef = imageRef
	updated.Status.CompletionTime = &now
	if updated.Status.StartTime == nil {
		updated.Status.StartTime = &now
	}
	status := metav1.ConditionFalse
	if phase == paasv1beta1.BuildPhaseSucceeded {
		status = metav1.ConditionTrue
	}
	apimeta.SetStatusCondition(&updated.Status.Conditions, metav1.Condition{
		Type:               paasv1beta1.ConditionBuildSucceeded,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: b.Generation,
	})
	if err := r.Status().Update(ctx, updated); err != nil {
		return err
	}
	r.reportBuildSeconds(b, now.Time)
	r.notifyFinished(ctx, b, phase, reason, message, imageRef)
	return nil
}

// reportBuildSeconds feeds the usage counter. It runs only after the terminal
// status was written, so a conflict-retried finish is not counted twice, and it
// skips Builds with no recorded start (existing_image, failed before a Pod).
func (r *BuildReconciler) reportBuildSeconds(b *paasv1beta1.Build, completed time.Time) {
	if r.OnBuildFinished == nil || b.Status.StartTime == nil {
		return
	}
	r.OnBuildFinished(b.Labels[paasv1beta1.LabelProjectID], completed.Sub(b.Status.StartTime.Time).Seconds())
}

// isOwnRegistryImage reports whether ref lives on the platform registry, which
// is in-cluster and needs credentials the anonymous public resolver does not have.
func (r *BuildReconciler) isOwnRegistryImage(ref string) bool {
	named, err := reference.ParseNormalizedNamed(ref)
	return err == nil && reference.Domain(named) == r.Config.RegistryHost
}

// finishExistingImage records the referenced image as the Build result, pinned
// to a digest when a resolver is configured (ADR-0088). Permanent resolution
// failures fail the Build; anything else is retried with backoff.
func (r *BuildReconciler) finishExistingImage(ctx context.Context, b *paasv1beta1.Build) (ctrl.Result, error) {
	ref := b.Spec.Source.ExistingImage
	resolved, err := r.resolveExistingImage(ctx, b, ref)
	switch {
	case errors.Is(err, ErrImageNotFound):
		return ctrl.Result{}, r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, reasonImageNotFound, "the existing image was not found in its registry", "")
	case errors.Is(err, ErrImageRegistryNotAllowed):
		return ctrl.Result{}, r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, reasonImageRegistryNotAllowed, "the existing image's registry is not allowed", "")
	case errors.Is(err, ErrSharedImageNotPinned):
		return ctrl.Result{}, r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, reasonSharedImageNotPinned, "an image of another project on the platform registry must be pinned by digest", "")
	case errors.Is(err, ErrInvalidArgument):
		// A reference the Service would have refused: retrying cannot fix it.
		return ctrl.Result{}, r.finish(ctx, b, paasv1beta1.BuildPhaseFailed, reasonInvalidImage, "the existing image reference is not valid", "")
	case err != nil:
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, r.finish(ctx, b, paasv1beta1.BuildPhaseSucceeded, reasonSucceeded, "existing image recorded", resolved)
}

// resolveExistingImage returns the reference to record: pinned to a digest by
// the matching resolver, or as given when none is configured. An image on the
// platform registry must belong to the Build's project whether or not it is
// resolved, so the check does not depend on build-admin having run.
func (r *BuildReconciler) resolveExistingImage(ctx context.Context, b *paasv1beta1.Build, ref string) (string, error) {
	if r.isOwnRegistryImage(ref) {
		projectID := b.Labels[paasv1beta1.LabelProjectID]
		if err := validateOwnRegistryScope(ref, r.Config.RegistryHost, projectID); err != nil {
			return "", err
		}
		// Another project's image is already pinned by digest (checked above) and
		// this project holds no pull right on it, so there is nothing to resolve.
		if owner, _, _ := OwnRegistryImageProject(ref, r.Config.RegistryHost); owner != projectID || r.OwnDigestResolver == nil {
			return ref, nil
		}
		return r.OwnDigestResolver.ResolveOwnDigest(ctx, projectID, ref)
	}
	if r.DigestResolver == nil {
		return ref, nil
	}
	return r.DigestResolver.ResolveDigest(ctx, ref)
}

// syncActiveLabel keeps LabelBuildActive on exactly the unfinished Builds, which
// is the set the admission lists (IMP-18).
func (r *BuildReconciler) syncActiveLabel(ctx context.Context, b *paasv1beta1.Build) error {
	_, has := b.Labels[paasv1beta1.LabelBuildActive]
	if has == !isTerminal(b.Status.Phase) {
		return nil
	}
	if has {
		delete(b.Labels, paasv1beta1.LabelBuildActive)
	} else {
		if b.Labels == nil {
			b.Labels = map[string]string{}
		}
		b.Labels[paasv1beta1.LabelBuildActive] = "true"
	}
	return r.Update(ctx, b)
}

func isTerminal(p paasv1beta1.BuildPhase) bool {
	return p == paasv1beta1.BuildPhaseSucceeded || p == paasv1beta1.BuildPhaseFailed || p == paasv1beta1.BuildPhaseCancelled
}

// cancel honours CancelBuild: it removes the Pod (a missing one is fine, the
// Build may still be queued) and then records the Cancelled phase, so a retry
// after a failed status write finds no Pod and finishes the job.
func (r *BuildReconciler) cancel(ctx context.Context, b *paasv1beta1.Build) error {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: b.Namespace, Name: b.Name}}
	if err := r.Delete(ctx, pod); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete build pod: %w", err)
	}
	return r.finish(ctx, b, paasv1beta1.BuildPhaseCancelled, reasonCancelled, "the build was cancelled", "")
}

// SetupWithManager watches Builds and the Pods they own.
func (r *BuildReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.Build{}).
		Owns(&corev1.Pod{}).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []reconcile.Request {
			return WaitingBuildsOnPodRelease(ctx, mgr.GetClient(), o)
		})).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
