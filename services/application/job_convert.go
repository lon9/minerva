package application

import (
	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/resourcestatus"
	"github.com/lon9/minerva/pkg/workloadspec"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func jobToProto(j *paasv1beta1.Job) *applicationv1.Job {
	out := &applicationv1.Job{
		JobId:            j.Name,
		Name:             j.Spec.Name,
		Etag:             etag.FromResourceVersion(j.ResourceVersion),
		ProjectId:        j.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:    j.Labels[paasv1beta1.LabelEnvironmentID],
		Settings:         jobSettingsToProto(&j.Spec),
		Labels:           managedlabel.Extract(j.Labels),
		LastScheduleTime: timestampOf(j.Status.LastScheduleTime),
		LastSuccessTime:  timestampOf(j.Status.LastSuccessTime),
		CreateTime:       timestamppb.New(j.CreationTimestamp.Time),
		Status:           resourcestatus.FromConditions(j.Status.Conditions, false),
	}
	for _, c := range j.Status.Conditions {
		out.Conditions = append(out.Conditions, &applicationv1.JobCondition{
			Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	return out
}

func timestampOf(t *metav1.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(t.Time)
}

func jobSettingsToProto(s *paasv1beta1.JobSpec) *applicationv1.JobSettings {
	env := make([]*applicationv1.EnvVar, len(s.Container.Env))
	for i, e := range s.Container.Env {
		env[i] = &applicationv1.EnvVar{Name: e.Name, Value: e.Value}
	}
	policy := applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_UNSPECIFIED
	switch s.ConcurrencyPolicy {
	case paasv1beta1.JobConcurrencyForbid:
		policy = applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_FORBID
	case paasv1beta1.JobConcurrencyAllow:
		policy = applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_ALLOW
	}
	return &applicationv1.JobSettings{
		DisplayName:             s.DisplayName,
		BuildId:                 s.BuildRef,
		Container:               &applicationv1.JobContainer{Command: s.Container.Command, Args: s.Container.Args, Env: env},
		ConfigRef:               s.ConfigRef,
		Resources:               workloadspec.ResourcesToProto(s.Resources),
		Schedule:                s.Schedule,
		ConcurrencyPolicy:       policy,
		StartingDeadlineSeconds: s.StartingDeadlineSeconds,
		ActiveDeadlineSeconds:   s.ActiveDeadlineSeconds,
		BackoffLimit:            s.BackoffLimit,
		Volumes:                 volumeMountsToProto(s.Volumes),
	}
}

// jobSpecFromProto maps request settings to a spec. A malformed resource
// quantity is the caller's mistake and is reported as ErrInvalidArgument; every
// other rule is the service's. Unset fields stay zero so the service applies
// its defaults.
func jobSpecFromProto(s *applicationv1.JobSettings) (paasv1beta1.JobSpec, error) {
	resources, err := resourcesFromProto(s.GetResources())
	if err != nil {
		return paasv1beta1.JobSpec{}, err
	}
	var env []paasv1beta1.EnvVar
	for _, e := range s.GetContainer().GetEnv() {
		env = append(env, paasv1beta1.EnvVar{Name: e.GetName(), Value: e.GetValue()})
	}
	var policy paasv1beta1.JobConcurrencyPolicy
	switch s.GetConcurrencyPolicy() {
	case applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_FORBID:
		policy = paasv1beta1.JobConcurrencyForbid
	case applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_ALLOW:
		policy = paasv1beta1.JobConcurrencyAllow
	}
	return paasv1beta1.JobSpec{
		DisplayName: s.GetDisplayName(),
		BuildRef:    s.GetBuildId(),
		Container: paasv1beta1.JobContainerSpec{
			Command: s.GetContainer().GetCommand(), Args: s.GetContainer().GetArgs(), Env: env,
		},
		ConfigRef:               s.GetConfigRef(),
		Resources:               resources,
		Schedule:                s.GetSchedule(),
		ConcurrencyPolicy:       policy,
		StartingDeadlineSeconds: s.GetStartingDeadlineSeconds(),
		ActiveDeadlineSeconds:   s.GetActiveDeadlineSeconds(),
		BackoffLimit:            s.GetBackoffLimit(),
		Volumes:                 volumeMountsFromProto(s.GetVolumes()),
	}, nil
}

func jobRunToProto(r JobRun) *applicationv1.JobRun {
	trigger := applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_UNSPECIFIED
	switch r.Trigger {
	case paasv1beta1.JobTriggerManual:
		trigger = applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_MANUAL
	case paasv1beta1.JobTriggerSchedule:
		trigger = applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_SCHEDULE
	}
	status := resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_UNSPECIFIED, "Unknown", "")
	switch r.Phase {
	case JobRunRunning:
		status = resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resourcestatus.ReasonOrDefault(r.Reason, "Running"), r.Message)
	case JobRunSucceeded:
		status = resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Succeeded", "")
	case JobRunFailed:
		status = resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, resourcestatus.ReasonOrDefault(r.Reason, "Failed"), "")
	}
	out := &applicationv1.JobRun{
		RunName: r.Name, JobId: r.JobID, Trigger: trigger, Status: status, FailedPods: r.FailedPods,
	}
	if r.StartTime != nil {
		out.StartTime = timestamppb.New(*r.StartTime)
	}
	if r.CompletionTime != nil {
		out.CompletionTime = timestamppb.New(*r.CompletionTime)
	}
	return out
}
