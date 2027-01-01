package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/namereserve"
	"github.com/lon9/minerva/pkg/requestid"
	"github.com/lon9/minerva/pkg/workloadid"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

const (
	// MaxPendingRunRequests is how many RunJob requests one Job may have waiting
	// for the Orchestrator to start them.
	MaxPendingRunRequests = 10
	// MaxActiveRuns is how many runs (started or still waiting) one Job may have
	// at once before RunJob is refused.
	MaxActiveRuns = 10
)

// JobRunPhase is the coarse state of one run, mapped from its batch/v1 Job.
type JobRunPhase string

const (
	JobRunRunning   JobRunPhase = "Running"
	JobRunSucceeded JobRunPhase = "Succeeded"
	JobRunFailed    JobRunPhase = "Failed"
)

// JobRun is one run of a Job as ListJobRuns reports it.
type JobRun struct {
	Name           string
	JobID          string
	Trigger        string
	Phase          JobRunPhase
	StartTime      *time.Time
	CompletionTime *time.Time
	// FailedPods counts Pods that failed and were retried within the run.
	FailedPods int32
	// Reason is the batch/v1 Job's failure reason for a Failed run. For a Running
	// run it names why no Pod can start (see podStartFailure), or is empty.
	Reason string
	// Message explains a Running run's Reason in words a tenant can act on.
	Message string
}

// JobService implements the Job operations over Job CRDs. Like Service it has
// no database. It never creates workloads: RunJob only records a run request on
// the Job, and the Orchestrator's JobReconciler starts the batch/v1 Job, so
// application-admin needs no write access to batch/v1 (ADR-0085, ADR-0082).
type JobService struct {
	client client.Client
	envs   *envensure.Ensurer
	newID  func() string
	// newRunID returns the id of a run request, the random part of its name.
	newRunID func() string
}

// NewJobService wires a JobService over a Kubernetes client and Project
// Service's environment directory.
func NewJobService(c client.Client, envs envensure.Directory) *JobService {
	return &JobService{
		client:   c,
		envs:     envensure.New(c, envs),
		newID:    func() string { return workloadid.New(workloadid.Job) },
		newRunID: workloadid.NewSuffix,
	}
}

// JobCreateInput is the input of CreateJob. Unset limits take their defaults.
type JobCreateInput struct {
	ProjectID     string
	EnvironmentID string
	Spec          paasv1beta1.JobSpec
	// Labels may hold only the reserved paas.dev/managed-by label (ADR-0130).
	Labels map[string]string
}

// JobUpdateInput is the input of UpdateJob: the fields of Resource named in UpdateMask change
// and the rest is kept. A set Resource.Etag must match the stored one.
type JobUpdateInput struct {
	ProjectID     string
	EnvironmentID string
	JobID         string
	Resource      *applicationv1.Job
	UpdateMask    *fieldmaskpb.FieldMask
}

// CreateJob creates a Job in the environment's Namespace. It returns
// *envensure.NamespaceNotReadyError (retryable) until the Orchestrator has
// created that Namespace.
func (s *JobService) CreateJob(ctx context.Context, in JobCreateInput) (*paasv1beta1.Job, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	spec := in.Spec
	if spec.DisplayName == "" {
		spec.DisplayName = spec.Name
	}
	if err := normalizeJobSpec(&spec); err != nil {
		return nil, err
	}
	if err := validateLabels(in.Labels); err != nil {
		return nil, err
	}
	if err := s.envs.Ensure(ctx, in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	namespace := paasv1beta1.NamespaceName(in.EnvironmentID)
	if err := s.checkBuild(ctx, namespace, spec.BuildRef); err != nil {
		return nil, err
	}
	if err := checkMountedVolumes(ctx, s.client, namespace, "", spec.Volumes); err != nil {
		return nil, err
	}
	if err := s.requireFreeName(ctx, namespace, spec.Name); err != nil {
		return nil, err
	}
	jobName := s.newID()
	reservation, err := namereserve.Reserve(ctx, s.client, namespace, jobNameScope, spec.Name, jobName, s.jobExists(namespace))
	if errors.Is(err, namereserve.ErrTaken) {
		return nil, ErrNameTaken
	}
	if err != nil {
		return nil, fmt.Errorf("application: reserve job name: %w", err)
	}
	job := &paasv1beta1.Job{
		Name:      jobName,
		Namespace: namespace,
		Labels: managedlabel.Merge(map[string]string{
			paasv1beta1.LabelProjectID:     in.ProjectID,
			paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
			paasv1beta1.LabelName:          spec.Name,
		}, in.Labels),
		Spec: spec,
	}
	if err := s.client.Create(ctx, job); err != nil {
		return nil, s.releaseAfter(ctx, reservation, fmt.Errorf("application: create job: %w", err))
	}
	if err := reservation.Attach(ctx, job); err != nil {
		// Without the owner the name would stay reserved after the Job is deleted, so undo the create.
		if delErr := s.client.Delete(ctx, job); delErr != nil && !apierrors.IsNotFound(delErr) {
			err = fmt.Errorf("%w (and removing the job failed: %v)", err, delErr)
		}
		return nil, s.releaseAfter(ctx, reservation, fmt.Errorf("application: reserve job name: %w", err))
	}
	return job, nil
}

// jobNameScope is the namereserve scope of Job names: Jobs are unique among themselves only.
const jobNameScope = "job"

// jobExists tells namereserve whether the Job a reservation was made for has been created.
func (s *JobService) jobExists(namespace string) namereserve.HolderExists {
	return func(ctx context.Context, name string) (bool, error) {
		var job paasv1beta1.Job
		err := s.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &job)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}
}

// releaseAfter gives the reservation up and returns cause; a failure to release is added to it.
func (s *JobService) releaseAfter(ctx context.Context, reservation *namereserve.Reservation, cause error) error {
	if err := reservation.Release(ctx); err != nil {
		return fmt.Errorf("%w (and releasing the name failed: %v)", cause, err)
	}
	return cause
}

// requireFreeName rejects a name another Job in the Namespace already uses, before a reservation
// is taken. The check is not atomic with the create; the reservation is what makes the name unique.
func (s *JobService) requireFreeName(ctx context.Context, namespace, name string) error {
	var list paasv1beta1.JobList
	if err := s.client.List(ctx, &list, client.InNamespace(namespace), client.MatchingLabels{paasv1beta1.LabelName: name}); err != nil {
		return fmt.Errorf("application: list jobs: %w", err)
	}
	if len(list.Items) > 0 {
		return ErrNameTaken
	}
	return nil
}

// checkBuild requires a Build with an image: the Job would otherwise sit on
// ImageUnavailable until one appears.
func (s *JobService) checkBuild(ctx context.Context, namespace, buildID string) error {
	var b paasv1beta1.Build
	err := s.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: buildID}, &b)
	if apierrors.IsNotFound(err) {
		return ErrBuildNotFound
	}
	if err != nil {
		return fmt.Errorf("application: get build %s: %w", buildID, err)
	}
	if b.Status.Phase != paasv1beta1.BuildPhaseSucceeded || b.Status.ImageRef == "" {
		return ErrBuildNotSucceeded
	}
	return nil
}

// GetJob returns one Job. An environment that belongs to another project is
// reported exactly like a missing job.
func (s *JobService) GetJob(ctx context.Context, projectID, environmentID, jobID string) (*paasv1beta1.Job, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateJobID(jobID); err != nil {
		return nil, err
	}
	if err := s.requireOwnedEnvironment(ctx, projectID, environmentID); err != nil {
		return nil, err
	}
	var job paasv1beta1.Job
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: jobID}, &job)
	if apierrors.IsNotFound(err) {
		return nil, ErrJobNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("application: get job %s: %w", jobID, err)
	}
	return &job, nil
}

// ListJobs pages through the environment's Jobs in id order; a non-empty name keeps only the Job
// with that name. An environment with no Environment CRD yet simply has no Jobs.
func (s *JobService) ListJobs(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Job, string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, "", err
	}
	exists, err := s.envs.ListScope(ctx, projectID, environmentID)
	if err != nil {
		return nil, "", err
	}
	if !exists {
		return nil, "", nil
	}
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	opts := []client.ListOption{client.InNamespace(paasv1beta1.NamespaceName(environmentID))}
	if name != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelName: name})
	}
	var list paasv1beta1.JobList
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, "", fmt.Errorf("application: list jobs: %w", err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	start := sort.Search(len(items), func(i int) bool { return items[i].Name > after })
	items = items[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(items) <= limit {
		return items, "", nil
	}
	return items[:limit], encodePageToken(items[limit-1].Name), nil
}

// UpdateJob changes the settings of in.Resource named in in.UpdateMask. name is immutable
// (fieldmask.ErrImmutable unless set to the current value), a stale etag is refused with
// etag.ErrMismatch, and the Build is checked only when the Build changes: a Job keeps working on a
// Build that has since been garbage collected. Run requests not yet started are annotations, so
// reading and writing the whole object keeps them. The Orchestrator writes the same object
// (status, consumed run requests), so a conflict is routine and the read-modify-write is retried
// before giving up.
func (s *JobService) UpdateJob(ctx context.Context, in JobUpdateInput) (*paasv1beta1.Job, error) {
	resource := in.Resource
	if resource == nil {
		resource = &applicationv1.Job{}
	}
	paths, err := fieldmask.Resolve(resource, in.UpdateMask)
	if err != nil {
		return nil, invalidArgument("%v", err)
	}
	if err := requireJobUpdatable(paths); err != nil {
		return nil, err
	}
	var updated *paasv1beta1.Job
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		job, err := s.GetJob(ctx, in.ProjectID, in.EnvironmentID, in.JobID)
		if err != nil {
			return err
		}
		spec, labels, err := s.updatedSpec(ctx, job, resource, paths)
		if err != nil {
			return err
		}
		job.Spec = spec
		job.Labels = labels
		if err := s.client.Update(ctx, job); err != nil {
			return err
		}
		updated = job
		return nil
	})
	switch {
	case apierrors.IsConflict(err):
		return nil, ErrConflict
	case err != nil && !isDomainError(err):
		return nil, fmt.Errorf("application: update job %s: %w", in.JobID, err)
	case err != nil:
		return nil, err
	}
	return updated, nil
}

// updatedSpec returns the spec and the object labels job would have after the masked fields of
// resource are applied.
func (s *JobService) updatedSpec(ctx context.Context, job *paasv1beta1.Job, resource *applicationv1.Job, paths []string) (paasv1beta1.JobSpec, map[string]string, error) {
	current := jobToProto(job)
	if err := fieldmask.CheckImmutable(current, resource, paths); err != nil {
		return paasv1beta1.JobSpec{}, nil, err
	}
	if err := etag.Check(current.GetEtag(), resource.GetEtag()); err != nil {
		return paasv1beta1.JobSpec{}, nil, err
	}
	merged := proto.Clone(current).(*applicationv1.Job)
	if err := fieldmask.Apply(merged, resource, paths); err != nil {
		return paasv1beta1.JobSpec{}, nil, invalidArgument("%v", err)
	}
	spec, err := jobSpecFromProto(merged.GetSettings())
	if err != nil {
		return paasv1beta1.JobSpec{}, nil, err
	}
	spec.Name = job.Spec.Name
	if err := normalizeJobSpec(&spec); err != nil {
		return spec, nil, err
	}
	if spec.BuildRef != job.Spec.BuildRef {
		if err := s.checkBuild(ctx, job.Namespace, spec.BuildRef); err != nil {
			return spec, nil, err
		}
	}
	if !slices.Equal(spec.Volumes, job.Spec.Volumes) {
		if err := checkMountedVolumes(ctx, s.client, job.Namespace, job.Name, spec.Volumes); err != nil {
			return spec, nil, err
		}
	}
	labels := job.Labels
	if touches(paths, "labels") {
		if err := validateLabels(merged.GetLabels()); err != nil {
			return spec, nil, err
		}
		labels = managedlabel.Merge(job.Labels, merged.GetLabels())
	}
	return spec, labels, nil
}

// DeleteJob deletes the Job CRD only. Its CronJob, batch/v1 Jobs and Pods carry
// an ownerReference to it and are garbage collected by Kubernetes.
func (s *JobService) DeleteJob(ctx context.Context, projectID, environmentID, jobID string) error {
	job, err := s.GetJob(ctx, projectID, environmentID, jobID)
	if err != nil {
		return err
	}
	if err := s.client.Delete(ctx, job); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("application: delete job %s: %w", jobID, err)
	}
	return nil
}

// RunJob requests one run and returns its name. The request is a uniquely named
// annotation merged into the Job, so concurrent calls neither conflict nor
// overwrite each other; the Orchestrator starts the run and removes the annotation.
// With a requestID the run's name is derived from it, and a repeat of the call
// returns the run already requested or started instead of requesting another.
func (s *JobService) RunJob(ctx context.Context, projectID, environmentID, jobID, requestID string) (string, error) {
	if len(requestID) > requestid.MaxLength {
		return "", invalidArgument("request_id must be at most %d characters", requestid.MaxLength)
	}
	job, err := s.GetJob(ctx, projectID, environmentID, jobID)
	if err != nil {
		return "", err
	}
	var runID string
	if requestID == "" {
		runID = s.newRunID()
	} else {
		runID = requestid.Suffix("run-job", requestID)
		exists, err := s.runExists(ctx, job, runID)
		if err != nil {
			return "", err
		}
		if exists {
			return paasv1beta1.JobRunName(jobID, runID), nil
		}
	}
	if err := s.checkBuild(ctx, job.Namespace, job.Spec.BuildRef); err != nil {
		return "", err
	}
	if err := s.checkRunCapacity(ctx, job); err != nil {
		return "", err
	}
	if err := s.checkNoOverlapForVolume(ctx, job); err != nil {
		return "", err
	}
	patch := client.MergeFrom(job.DeepCopy())
	if job.Annotations == nil {
		job.Annotations = map[string]string{}
	}
	job.Annotations[paasv1beta1.JobRunAnnotation(runID)] = time.Now().UTC().Format(time.RFC3339)
	if err := s.client.Patch(ctx, job, patch); err != nil {
		if apierrors.IsNotFound(err) {
			return "", ErrJobNotFound
		}
		return "", fmt.Errorf("application: request run of job %s: %w", jobID, err)
	}
	return paasv1beta1.JobRunName(jobID, runID), nil
}

// runExists reports whether the run is still waiting to start or has a batch/v1
// Job. The Orchestrator creates that Job before it removes the request
// annotation, so a run is visible in at least one of the two.
func (s *JobService) runExists(ctx context.Context, job *paasv1beta1.Job, runID string) (bool, error) {
	if _, pending := job.Annotations[paasv1beta1.JobRunAnnotation(runID)]; pending {
		return true, nil
	}
	// Listed rather than read by name: application-admin's RBAC grants list on batch Jobs, not get.
	var list batchv1.JobList
	if err := s.client.List(ctx, &list, client.InNamespace(job.Namespace), client.MatchingLabels{paasv1beta1.LabelJobID: job.Name}); err != nil {
		return false, fmt.Errorf("application: look up earlier run of job %s: %w", job.Name, err)
	}
	name := paasv1beta1.JobRunName(job.Name, runID)
	return slices.ContainsFunc(list.Items, func(run batchv1.Job) bool { return run.Name == name }), nil
}

// checkRunCapacity bounds what one Job can have in flight: RunJob is a cheap
// call that starts a workload, and the environment's ResourceQuota caps Pods
// but not the number of batch/v1 Jobs, so without this a loop of RunJob calls
// would pile up Jobs (and the annotations that request them).
func (s *JobService) checkRunCapacity(ctx context.Context, job *paasv1beta1.Job) error {
	if len(paasv1beta1.JobRunRequests(job.Annotations)) >= MaxPendingRunRequests {
		return ErrTooManyRuns
	}
	var list batchv1.JobList
	if err := s.client.List(ctx, &list, client.InNamespace(job.Namespace), client.MatchingLabels{paasv1beta1.LabelJobID: job.Name}); err != nil {
		return fmt.Errorf("application: list runs of job %s: %w", job.Name, err)
	}
	active := 0
	for i := range list.Items {
		if jobRunOf(&list.Items[i], job.Name).Phase == JobRunRunning {
			active++
		}
	}
	if active+len(paasv1beta1.JobRunRequests(job.Annotations)) >= MaxActiveRuns {
		return ErrTooManyRuns
	}
	return nil
}

// checkNoOverlapForVolume refuses a manual run of a Job with a Volume while another run is
// waiting or going: the Volume has one holder, so the second Pod would sit Pending until the
// first ends. The scheduled runs never overlap (the CronJob forbids it), and the check is
// stateless: it reads the runs that exist now (ADR-0176).
func (s *JobService) checkNoOverlapForVolume(ctx context.Context, job *paasv1beta1.Job) error {
	if len(job.Spec.Volumes) == 0 {
		return nil
	}
	if len(paasv1beta1.JobRunRequests(job.Annotations)) > 0 {
		return fmt.Errorf("%w: another run of the job is waiting to start", ErrVolumeInUse)
	}
	var list batchv1.JobList
	if err := s.client.List(ctx, &list, client.InNamespace(job.Namespace), client.MatchingLabels{paasv1beta1.LabelJobID: job.Name}); err != nil {
		return fmt.Errorf("application: list runs of job %s: %w", job.Name, err)
	}
	for i := range list.Items {
		if jobRunOf(&list.Items[i], job.Name).Phase == JobRunRunning {
			return fmt.Errorf("%w: another run of the job is still going", ErrVolumeInUse)
		}
	}
	return nil
}

// ListJobRuns returns the Job's runs, newest first, from the batch/v1 Jobs
// labelled with it. History is whatever batch/v1 still holds (ADR-0085).
func (s *JobService) ListJobRuns(ctx context.Context, projectID, environmentID, jobID string) ([]JobRun, error) {
	job, err := s.GetJob(ctx, projectID, environmentID, jobID)
	if err != nil {
		return nil, err
	}
	var list batchv1.JobList
	if err := s.client.List(ctx, &list, client.InNamespace(job.Namespace), client.MatchingLabels{paasv1beta1.LabelJobID: jobID}); err != nil {
		return nil, fmt.Errorf("application: list runs of job %s: %w", jobID, err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreationTimestamp.Equal(&items[j].CreationTimestamp) {
			return items[j].CreationTimestamp.Before(&items[i].CreationTimestamp)
		}
		return items[i].Name > items[j].Name
	})
	runs := make([]JobRun, len(items))
	for i := range items {
		runs[i] = jobRunOf(&items[i], jobID)
	}
	if err := s.explainStuckRuns(ctx, job.Namespace, runs); err != nil {
		return nil, err
	}
	return runs, nil
}

// explainStuckRuns sets Reason and Message on Running runs whose Pod cannot
// start (a root image under runAsNonRoot, an image that cannot be pulled).
// batch/v1 keeps such a run Active until its deadline, so without this the run
// reads "Running" for up to an hour. The Pods are listed only when a run is
// Running.
func (s *JobService) explainStuckRuns(ctx context.Context, namespace string, runs []JobRun) error {
	if !slices.ContainsFunc(runs, func(r JobRun) bool { return r.Phase == JobRunRunning }) {
		return nil
	}
	var pods corev1.PodList
	if err := s.client.List(ctx, &pods, client.InNamespace(namespace), client.HasLabels{batchv1.JobNameLabel}); err != nil {
		return fmt.Errorf("application: list pods of job runs: %w", err)
	}
	for i := range runs {
		if runs[i].Phase != JobRunRunning {
			continue
		}
		for j := range pods.Items {
			if pods.Items[j].Labels[batchv1.JobNameLabel] != runs[i].Name {
				continue
			}
			if reason, message, ok := podStartFailure(&pods.Items[j]); ok {
				runs[i].Reason, runs[i].Message = reason, message
				break
			}
		}
	}
	return nil
}

// Reasons a Job run's Pod cannot start. They match the Application ones
// (services/orchestrator) so clients treat them the same way.
const (
	reasonNonRootRequired = "NonRootRequired"
	reasonImagePullFailed = "ImagePullFailed"

	messageNonRootRequired = "the image runs as root; set a non-root USER in its Dockerfile"
)

// podStartFailure reports why a Pod's container cannot start, for the failures
// that only a change of the image can fix.
func podStartFailure(pod *corev1.Pod) (reason, message string, ok bool) {
	for _, cs := range pod.Status.ContainerStatuses {
		w := cs.State.Waiting
		if w == nil {
			continue
		}
		switch {
		case w.Reason == "CreateContainerConfigError" && strings.Contains(w.Message, "image will run as root"):
			return reasonNonRootRequired, messageNonRootRequired, true
		case w.Reason == "ImagePullBackOff" || w.Reason == "ErrImagePull" || w.Reason == "InvalidImageName":
			return reasonImagePullFailed, w.Message, true
		}
	}
	return "", "", false
}

func jobRunOf(j *batchv1.Job, jobID string) JobRun {
	run := JobRun{
		Name:       j.Name,
		JobID:      jobID,
		Trigger:    j.Labels[paasv1beta1.LabelJobTrigger],
		Phase:      JobRunRunning,
		FailedPods: j.Status.Failed,
	}
	if j.Status.StartTime != nil {
		t := j.Status.StartTime.Time
		run.StartTime = &t
	}
	if j.Status.CompletionTime != nil {
		t := j.Status.CompletionTime.Time
		run.CompletionTime = &t
	}
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			run.Phase = JobRunSucceeded
		case batchv1.JobFailed:
			run.Phase, run.Reason = JobRunFailed, c.Reason
		}
	}
	return run
}

// requireOwnedEnvironment checks the Environment CRD exists and belongs to the
// project, mapping both failures to ErrJobNotFound.
func (s *JobService) requireOwnedEnvironment(ctx context.Context, projectID, environmentID string) error {
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) || errors.Is(err, envensure.ErrProjectMismatch) {
		return ErrJobNotFound
	}
	return err
}

// isDomainError reports whether err is one of this package's own sentinel or
// typed errors, which callers map themselves, as opposed to an unexpected failure.
func isDomainError(err error) bool {
	var notReady *envensure.NamespaceNotReadyError
	return errors.Is(err, ErrJobNotFound) || errors.Is(err, ErrBuildNotFound) || errors.Is(err, ErrBuildNotSucceeded) ||
		errors.Is(err, ErrInvalidArgument) || errors.Is(err, ErrConflict) || errors.Is(err, ErrNameTaken) ||
		errors.Is(err, fieldmask.ErrImmutable) || errors.Is(err, etag.ErrMismatch) || errors.Is(err, etag.ErrRequired) || errors.Is(err, envensure.ErrEnvironmentNotFound) ||
		errors.As(err, &notReady)
}
