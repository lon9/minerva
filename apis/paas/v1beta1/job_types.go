package v1beta1

import (
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelJobID labels a Job with its own id and the batch/v1 CronJob/Job/Pods
	// it produces, so ListJobRuns can find a Job's runs from the informer cache
	// (ADR-0085).
	LabelJobID = "paas.dev/job-id"
	// LabelWorkloadKind and LabelWorkloadID are the workload identity Workload
	// Observability collects logs by (ADR-0079, ADR-0085): kind is
	// "application" or "job" and id is the workload's own id.
	LabelWorkloadKind = "paas.dev/workload-kind"
	LabelWorkloadID   = "paas.dev/workload-id"
	// LabelBuildID labels a Build Pod with the Build that owns it. Only Build
	// Pods carry it (they have no LabelWorkloadKind), so the Environment's
	// NetworkPolicies use its absence to keep Build Pods out of same-Namespace
	// traffic (ADR-0070).
	LabelBuildID = "paas.dev/build-id"
	// LabelBuildActive ("true") marks a Build that has not finished. The Build
	// admission lists only these, so its cost follows the unfinished Builds and
	// not every Build still waiting out its retention (TST-06, IMP-18). The
	// reconciler adds it to an unfinished Build and drops it at the end.
	LabelBuildActive = "paas.dev/build-active"
	// WorkloadKindApplication and WorkloadKindJob are the LabelWorkloadKind
	// values of an Application's and a Job's Pods.
	WorkloadKindApplication = "application"
	WorkloadKindJob         = "job"

	// LabelJobTrigger says what started a batch/v1 Job: TriggerManual (RunJob) or
	// TriggerSchedule (the CronJob).
	LabelJobTrigger    = "paas.dev/job-trigger"
	JobTriggerManual   = "manual"
	JobTriggerSchedule = "schedule"

	// annotationJobRunPrefix starts the annotation RunJob writes on a Job to
	// request one run; the suffix is the run id. The Orchestrator turns each
	// into a batch/v1 Job and removes the annotation, so the request survives a
	// crash between the two and needs no JobRun CRD (ADR-0085).
	annotationJobRunPrefix = "paas.dev/run-"

	// ConditionJobReady is True once the Job's CronJob (or, for a manual-only
	// Job, nothing at all) is in place.
	ConditionJobReady = "Ready"
)

// JobConcurrencyPolicy is what a scheduled Job does when the previous run is
// still going. Replace is deliberately not offered (ADR-0085).
// +kubebuilder:validation:Enum=Forbid;Allow
type JobConcurrencyPolicy string

const (
	JobConcurrencyForbid JobConcurrencyPolicy = "Forbid"
	JobConcurrencyAllow  JobConcurrencyPolicy = "Allow"
)

// JobContainerSpec is how a Job's container is started. Unlike a Release's it
// has no port or probes: a Job runs to completion and is never routed to.
type JobContainerSpec struct {
	// Command and Args are copied into every CronJob, batch Job and Pod, so they
	// are bounded to keep those objects well under etcd's size limit.
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=4096
	Command []string `json:"command,omitempty"`
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=4096
	Args []string `json:"args,omitempty"`
	// Env holds literal, non-secret variables; secrets go through configRef.
	Env []EnvVar `json:"env,omitempty"`
}

// JobSpec defines a run-to-completion workload: run by hand with RunJob, on a
// cron schedule, or both (ADR-0085). Unlike a Release it is mutable, except for name.
//
// +kubebuilder:validation:XValidation:rule="self.name == oldSelf.name",message="name is immutable"
// +kubebuilder:validation:XValidation:rule="!has(self.volumes) || size(self.volumes) == 0 || !has(self.concurrencyPolicy) || self.concurrencyPolicy != 'Allow'",message="a Job with a Volume cannot allow concurrent runs"
type JobSpec struct {
	// Name identifies the Job within its Environment (ADR-0130): a DNS-1035 label of at most 40
	// characters. It cannot be changed after creation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName"`
	// BuildRef names the Build whose image runs, resolved like a Release's.
	// +kubebuilder:validation:MinLength=1
	BuildRef  string           `json:"buildRef"`
	Container JobContainerSpec `json:"container,omitempty"`
	// ConfigRef optionally names a ConfigRevision in the same Namespace (ADR-0078).
	ConfigRef string        `json:"configRef,omitempty"`
	Resources *ResourceSpec `json:"resources,omitempty"`

	// Schedule is a five-field cron expression evaluated in UTC; empty means the
	// Job only runs when RunJob is called. Descriptors (@hourly), a seconds field
	// and TZ= prefixes are not accepted, so the shortest interval is one minute.
	// +kubebuilder:validation:Pattern=`^[0-9*/,A-Za-z?-]+( [0-9*/,A-Za-z?-]+){4}$`
	Schedule string `json:"schedule,omitempty"`
	// +kubebuilder:default=Forbid
	ConcurrencyPolicy JobConcurrencyPolicy `json:"concurrencyPolicy,omitempty"`
	// StartingDeadlineSeconds is how late a scheduled run may still start. It is
	// always a finite value (spike item 13).
	// +kubebuilder:default=60
	// +kubebuilder:validation:Minimum=1
	StartingDeadlineSeconds int32 `json:"startingDeadlineSeconds,omitempty"`
	// ActiveDeadlineSeconds bounds one run, at most six hours.
	// +kubebuilder:default=3600
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=21600
	ActiveDeadlineSeconds int32 `json:"activeDeadlineSeconds,omitempty"`
	// BackoffLimit is how many times a failed Pod is retried within one run.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=6
	BackoffLimit int32 `json:"backoffLimit,omitempty"`
	// Volumes are mounted into the container (ADR-0176). A ReadWriteOnce Volume has one holder,
	// so a scheduled run never overlaps the previous one, and a manual run that would overlap
	// another run of a Job using the same Volume is refused by the Application Service.
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:XValidation:rule="self.all(a, self.exists_one(b, b.mountPath == a.mountPath))",message="each mountPath is used once"
	// +listType=map
	// +listMapKey=volumeRef
	Volumes []VolumeMount `json:"volumes,omitempty"`
}

// JobStatus is the observed state of a Job, written by the Orchestrator.
type JobStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	LastScheduleTime   *metav1.Time       `json:"lastScheduleTime,omitempty"`
	LastSuccessTime    *metav1.Time       `json:"lastSuccessTime,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Job is a run-to-completion workload in one Environment Namespace.
type Job struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   JobSpec   `json:"spec,omitempty"`
	Status JobStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// JobList contains a list of Job.
type JobList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Job `json:"items"`
}

func init() {
	register(&Job{}, &JobList{})
}

// JobRunAnnotation is the annotation key requesting the run runID.
func JobRunAnnotation(runID string) string { return annotationJobRunPrefix + runID }

// JobRunRequests returns the run ids requested on a Job and not yet started.
func JobRunRequests(annotations map[string]string) []string {
	var ids []string
	for k := range annotations {
		if id, ok := strings.CutPrefix(k, annotationJobRunPrefix); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// JobRunName is the batch/v1 Job name of the run runID of the Job jobName.
func JobRunName(jobName, runID string) string { return jobName + "-" + runID }
