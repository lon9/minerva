package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

const (
	reasonScheduled  = "Scheduled"
	reasonManualOnly = "ManualOnly"

	// runRequestTTL is how long a RunJob request may wait to be started. A request
	// parked behind a missing image or ConfigRevision must not start days later,
	// long after the caller stopped expecting it.
	runRequestTTL = 15 * time.Minute
)

// JobReconciler turns a Job into the K8s-native objects that run it (ADR-0085):
// a CronJob when it has a schedule, and one batch/v1 Job per RunJob request. Cron
// evaluation, retries and run history are batch/v1's, not ours.
type JobReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	// Config carries the Workload Identity audience and the gateway URL every run's Pod is given.
	Config Config
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
}

func (r *JobReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Reconcile brings one Job's CronJob in line with its spec and starts the runs
// requested since the last pass.
func (r *JobReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var job paasv1beta1.Job
	if err := r.Get(ctx, req.NamespacedName, &job); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !job.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}
	if err := r.dropExpiredRunRequests(ctx, &job); err != nil {
		return ctrl.Result{}, err
	}
	// The identity does not depend on the image: a Project admin may bind the Job
	// before its first Build finishes, and every run's Pod needs the account to exist.
	if err := r.ensureServiceAccount(ctx, &job); err != nil {
		return ctrl.Result{}, err
	}
	image, err := buildImage(ctx, r.Client, job.Namespace, job.Spec.BuildRef)
	if err != nil {
		return ctrl.Result{}, err
	}
	if image == "" {
		return ctrl.Result{}, r.setStatus(ctx, &job, nil, reasonImageUnavailable, fmt.Sprintf("Build %s has no image", job.Spec.BuildRef), metav1.ConditionFalse)
	}
	cfg, err := getConfigRevision(ctx, r.Client, job.Namespace, job.Spec.ConfigRef)
	if apierrors.IsNotFound(err) {
		return ctrl.Result{}, r.setStatus(ctx, &job, nil, reasonConfigNotFound, fmt.Sprintf("ConfigRevision %q does not exist", job.Spec.ConfigRef), metav1.ConditionFalse)
	}
	if err != nil {
		return ctrl.Result{}, err
	}

	// A suspended Environment stops the Job's schedule and holds manual runs back (DES-20). A held
	// request expires with runRequestTTL, so a resume never starts a run nobody is waiting for.
	suspended, err := environmentSuspended(ctx, r.Client, job.Namespace)
	if err != nil {
		return ctrl.Result{}, err
	}
	cron, err := r.applyCronJob(ctx, &job, image, cfg, suspended)
	if err != nil {
		return ctrl.Result{}, err
	}
	// A run that cannot be started is reported, but must not keep the status
	// stale or hold back the other requests.
	var runsErr error
	if !suspended {
		runsErr = r.startRequestedRuns(ctx, &job, image, cfg)
	}
	reason := reasonManualOnly
	if cron != nil {
		reason = reasonScheduled
	}
	return ctrl.Result{}, errors.Join(runsErr, r.setStatus(ctx, &job, cron, reason, "", metav1.ConditionTrue))
}

// ensureServiceAccount creates the Job's ServiceAccount once; every run's Pod
// gets its projected token minted for it (ADR-0063, ADR-0085).
func (r *JobReconciler) ensureServiceAccount(ctx context.Context, job *paasv1beta1.Job) error {
	err := r.Create(ctx, buildJobServiceAccount(job))
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("ensure service account of job %s: %w", job.Name, err)
	}
	return nil
}

// dropExpiredRunRequests removes the run requests older than runRequestTTL, and
// those whose time cannot be read, without starting them.
func (r *JobReconciler) dropExpiredRunRequests(ctx context.Context, job *paasv1beta1.Job) error {
	var expired []string
	for _, id := range paasv1beta1.JobRunRequests(job.Annotations) {
		requestedAt, err := time.Parse(time.RFC3339, job.Annotations[paasv1beta1.JobRunAnnotation(id)])
		if err != nil || r.now().Sub(requestedAt) > runRequestTTL {
			expired = append(expired, id)
		}
	}
	if len(expired) == 0 {
		return nil
	}
	patch := client.MergeFrom(job.DeepCopy())
	for _, id := range expired {
		delete(job.Annotations, paasv1beta1.JobRunAnnotation(id))
	}
	return client.IgnoreNotFound(r.Patch(ctx, job, patch))
}

// applyCronJob creates or updates the Job's CronJob, or removes it when the Job
// has no schedule. It returns the CronJob as it now stands, nil without one.
func (r *JobReconciler) applyCronJob(ctx context.Context, job *paasv1beta1.Job, image string, cfg *paasv1beta1.ConfigRevision, suspended bool) (*batchv1.CronJob, error) {
	if job.Spec.Schedule == "" {
		var existing batchv1.CronJob
		err := r.Get(ctx, client.ObjectKeyFromObject(job), &existing)
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !metav1.IsControlledBy(&existing, job) {
			return nil, nil
		}
		return nil, client.IgnoreNotFound(r.Delete(ctx, &existing))
	}
	desired := buildCronJob(job, image, r.Config.WorkloadIdentityAudience, r.Config.GatewayURL, cfg)
	if suspended {
		desired.Spec.Suspend = new(true)
	}
	err := ensureObject(ctx, r.Client, desired, desiredHash(desired.Spec), func(existing, want client.Object) {
		e, w := existing.(*batchv1.CronJob), want.(*batchv1.CronJob)
		e.Spec = w.Spec
		e.Labels = mergeLabels(e.Labels, w.Labels)
	})
	if err != nil {
		return nil, err
	}
	var cron batchv1.CronJob
	if err := r.Get(ctx, client.ObjectKeyFromObject(job), &cron); err != nil {
		return nil, err
	}
	return &cron, nil
}

// startRequestedRuns turns each run request annotation into a batch/v1 Job, then
// removes the annotation. Creating before removing makes a crash in between
// harmless: the next pass finds the Job already there and only drops the
// annotation. One request failing does not stop the others; the errors are joined.
func (r *JobReconciler) startRequestedRuns(ctx context.Context, job *paasv1beta1.Job, image string, cfg *paasv1beta1.ConfigRevision) error {
	ids := paasv1beta1.JobRunRequests(job.Annotations)
	slices.Sort(ids)
	var errs []error
	for _, id := range ids {
		if err := r.Create(ctx, buildManualRun(job, id, image, r.Config.WorkloadIdentityAudience, r.Config.GatewayURL, cfg)); err != nil && !apierrors.IsAlreadyExists(err) {
			errs = append(errs, fmt.Errorf("start run %s of job %s: %w", id, job.Name, err))
			continue
		}
		patch := client.MergeFrom(job.DeepCopy())
		delete(job.Annotations, paasv1beta1.JobRunAnnotation(id))
		if err := r.Patch(ctx, job, patch); err != nil {
			if apierrors.IsNotFound(err) {
				// The Job was deleted; the run it just started is garbage collected with it.
				return errors.Join(errs...)
			}
			errs = append(errs, fmt.Errorf("consume run request %s of job %s: %w", id, job.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (r *JobReconciler) setStatus(ctx context.Context, job *paasv1beta1.Job, cron *batchv1.CronJob, reason, message string, ready metav1.ConditionStatus) error {
	updated := job.DeepCopy()
	updated.Status.ObservedGeneration = job.Generation
	updated.Status.LastScheduleTime, updated.Status.LastSuccessTime = nil, nil
	if cron != nil {
		updated.Status.LastScheduleTime = cron.Status.LastScheduleTime
		updated.Status.LastSuccessTime = cron.Status.LastSuccessfulTime
	}
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionJobReady, Status: ready, Reason: reason, Message: message, ObservedGeneration: job.Generation,
	}, r.now())
	if equality.Semantic.DeepEqual(job.Status, updated.Status) {
		return nil
	}
	return r.Status().Update(ctx, updated)
}

// buildToJobRequests wakes the Jobs that run a Build which has just pushed an
// image; without it a Job parked on ImageUnavailable, or holding a run request,
// would wait for an unrelated change.
func (r *JobReconciler) buildToJobRequests(ctx context.Context, obj client.Object) []ctrl.Request {
	build, ok := obj.(*paasv1beta1.Build)
	if !ok || build.Status.ImageRef == "" {
		return nil
	}
	var jobs paasv1beta1.JobList
	if err := r.List(ctx, &jobs, client.InNamespace(build.Namespace)); err != nil {
		log.FromContext(ctx).Error(err, "listing Jobs for Build", "build", build.Name)
		return nil
	}
	var reqs []ctrl.Request
	for i := range jobs.Items {
		if jobs.Items[i].Spec.BuildRef == build.Name {
			reqs = append(reqs, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&jobs.Items[i])})
		}
	}
	return reqs
}

// SetupWithManager registers the reconciler for Job objects, waking it for the
// CronJobs it owns and the Builds its Jobs run.
func (r *JobReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.Job{}).
		Owns(&batchv1.CronJob{}).
		Watches(&paasv1beta1.Build{}, handler.EnqueueRequestsFromMapFunc(r.buildToJobRequests)).
		Watches(&paasv1beta1.Environment{}, handler.EnqueueRequestsFromMapFunc(
			environmentToRequests(r.Client, func() client.ObjectList { return &paasv1beta1.JobList{} }))).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
