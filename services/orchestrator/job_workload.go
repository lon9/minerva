package orchestrator

import (
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// jobHistoryLimit is how many finished runs a CronJob keeps, per outcome (ADR-0085).
	jobHistoryLimit int32 = 10
	// manualRunTTLSeconds is how long a finished manual run is kept (7 days).
	manualRunTTLSeconds int32 = 7 * 24 * 3600
	// cronTimeZone is fixed: schedules are UTC (ADR-0085).
	cronTimeZone = "Etc/UTC"
)

func jobLabels(job *paasv1beta1.Job) map[string]string {
	return map[string]string{
		paasv1beta1.LabelProjectID:     job.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID: job.Labels[paasv1beta1.LabelEnvironmentID],
		paasv1beta1.LabelJobID:         job.Name,
	}
}

// jobRunLabels are the labels of one run and its Pods: the Job's, plus the
// workload identity Workload Observability collects logs by, plus what started
// the run.
func jobRunLabels(job *paasv1beta1.Job, trigger string) map[string]string {
	labels := jobLabels(job)
	labels[paasv1beta1.LabelWorkloadKind] = paasv1beta1.WorkloadKindJob
	labels[paasv1beta1.LabelWorkloadID] = job.Name
	labels[paasv1beta1.LabelJobTrigger] = trigger
	return labels
}

func ownerOfJob(job *paasv1beta1.Job) []metav1.OwnerReference {
	return []metav1.OwnerReference{{
		APIVersion:         paasv1beta1.GroupVersion.String(),
		Kind:               "Job",
		Name:               job.Name,
		UID:                job.UID,
		Controller:         new(true),
		BlockOwnerDeletion: new(true),
	}}
}

// buildJobServiceAccount renders the Job's dedicated ServiceAccount, unprivileged
// like an Application's (ADR-0063, ADR-0085): no ambient token, and what it may
// do in Minerva is granted only by an explicit WorkloadIdentityBinding plus RoleBinding.
func buildJobServiceAccount(job *paasv1beta1.Job) *corev1.ServiceAccount {
	labels := jobLabels(job)
	labels[paasv1beta1.LabelWorkloadKind] = paasv1beta1.WorkloadKindJob
	labels[paasv1beta1.LabelWorkloadID] = job.Name
	return &corev1.ServiceAccount{
		Name: job.Name, Namespace: job.Namespace, Labels: labels, OwnerReferences: ownerOfJob(job),
		AutomountServiceAccountToken: new(false),
	}
}

// buildJobRunSpec renders what one run executes: a batch/v1 Job spec with the
// same isolation as an Application's Pods (ADR-0081). A run never retries in
// place (restartPolicy Never; backoffLimit starts fresh Pods). Its only
// credential is the projected Workload Identity token of the Job's own
// ServiceAccount, with the variables that say where to exchange it (ADR-0085).
func buildJobRunSpec(job *paasv1beta1.Job, trigger, imageRef, tokenAudience, gatewayURL string, cfg *paasv1beta1.ConfigRevision) batchv1.JobSpec {
	c := corev1.Container{
		Name:            containerName,
		Image:           imageRef,
		Command:         job.Spec.Container.Command,
		Args:            job.Spec.Container.Args,
		SecurityContext: isolatedContainerSecurityContext(),
		VolumeMounts:    []corev1.VolumeMount{{Name: workloadTokenVolume, MountPath: workloadTokenMountPath, ReadOnly: true}},
	}
	c.Env, c.EnvFrom = buildEnv(job.Spec.Container.Env, cfg)
	c.Env = append(platformEnv(job.Labels, gatewayURL), c.Env...)
	if r := job.Spec.Resources; r != nil {
		c.Resources = corev1.ResourceRequirements{Requests: r.Requests, Limits: r.Limits}
	}
	podSecurity := isolatedPodSecurityContext()
	podVolumes := []corev1.Volume{workloadTokenVolumeFor(tokenAudience)}
	if len(job.Spec.Volumes) > 0 {
		withVolumeFSGroup(podSecurity)
		pv, mounts := volumeMountsFor(job.Spec.Volumes)
		podVolumes = append(podVolumes, pv...)
		c.VolumeMounts = append(c.VolumeMounts, mounts...)
	}
	return batchv1.JobSpec{
		BackoffLimit:          new(job.Spec.BackoffLimit),
		ActiveDeadlineSeconds: new(int64(job.Spec.ActiveDeadlineSeconds)),
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: jobRunLabels(job, trigger)},
			Spec: corev1.PodSpec{
				ServiceAccountName:           job.Name,
				RestartPolicy:                corev1.RestartPolicyNever,
				RuntimeClassName:             new(runtimeClassGVisor),
				AutomountServiceAccountToken: new(false),
				SecurityContext:              podSecurity,
				Volumes:                      podVolumes,
				Containers:                   []corev1.Container{c},
			},
		},
	}
}

// buildCronJob renders the CronJob for a scheduled Job.
func buildCronJob(job *paasv1beta1.Job, imageRef, tokenAudience, gatewayURL string, cfg *paasv1beta1.ConfigRevision) *batchv1.CronJob {
	policy := batchv1.ForbidConcurrent
	// A ReadWriteOnce Volume has one holder: overlapping runs are skipped, whatever the spec says.
	if job.Spec.ConcurrencyPolicy == paasv1beta1.JobConcurrencyAllow && len(job.Spec.Volumes) == 0 {
		policy = batchv1.AllowConcurrent
	}
	return &batchv1.CronJob{
		Name: job.Name, Namespace: job.Namespace, Labels: jobLabels(job), OwnerReferences: ownerOfJob(job),
		Spec: batchv1.CronJobSpec{
			Schedule:                   job.Spec.Schedule,
			TimeZone:                   new(cronTimeZone),
			ConcurrencyPolicy:          policy,
			StartingDeadlineSeconds:    new(int64(job.Spec.StartingDeadlineSeconds)),
			SuccessfulJobsHistoryLimit: new(jobHistoryLimit),
			FailedJobsHistoryLimit:     new(jobHistoryLimit),
			JobTemplate: batchv1.JobTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: jobRunLabels(job, paasv1beta1.JobTriggerSchedule)},
				Spec:       buildJobRunSpec(job, paasv1beta1.JobTriggerSchedule, imageRef, tokenAudience, gatewayURL, cfg),
			},
		},
	}
}

// buildManualRun renders the batch/v1 Job of one RunJob request.
func buildManualRun(job *paasv1beta1.Job, runID, imageRef, tokenAudience, gatewayURL string, cfg *paasv1beta1.ConfigRevision) *batchv1.Job {
	spec := buildJobRunSpec(job, paasv1beta1.JobTriggerManual, imageRef, tokenAudience, gatewayURL, cfg)
	spec.TTLSecondsAfterFinished = new(manualRunTTLSeconds)
	return &batchv1.Job{
		Name: paasv1beta1.JobRunName(job.Name, runID), Namespace: job.Namespace,
		Labels: jobRunLabels(job, paasv1beta1.JobTriggerManual), OwnerReferences: ownerOfJob(job),
		Spec: spec,
	}
}
