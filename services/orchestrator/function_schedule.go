package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/function/invoker"
)

const (
	// scheduleStartingDeadlineSeconds is how late a tick may still start. The
	// shortest interval is a minute, so a longer window would only stack ticks.
	scheduleStartingDeadlineSeconds int64 = 300
	// scheduleDeadlineSlackSeconds is added to the Function's request timeout to
	// bound the whole invoker Pod (image pull and start-up included).
	scheduleDeadlineSlackSeconds int64 = 30
	// scheduleNameHashBytes keeps the CronJob name short: the schedule name can
	// be 40 characters, and a CronJob name is capped at 52.
	scheduleNameHashBytes = 4
)

// scheduleCronJobName is derived from the schedule name so a rename is a
// different CronJob, and short enough to always fit the 52-character cap.
func scheduleCronJobName(fn *paasv1beta1.Function, scheduleName string) string {
	sum := sha256.Sum256([]byte(scheduleName))
	return fn.Name + "-s" + hex.EncodeToString(sum[:scheduleNameHashBytes])
}

func scheduleLabels(fn *paasv1beta1.Function, scheduleName string) map[string]string {
	labels := functionLabels(fn)
	labels[paasv1beta1.LabelWorkloadKind] = paasv1beta1.WorkloadKindFunctionSchedule
	labels[paasv1beta1.LabelFunctionSchedule] = scheduleName
	return labels
}

// functionInternalURL is the in-cluster address of the Function: the
// ExternalName Service in front of the internal entryPoint, which needs no
// credentials (ADR-0111).
func functionInternalURL(fn *paasv1beta1.Function, path string) string {
	return "http://" + fn.Name + "." + fn.Namespace + ".svc" + path
}

// buildFunctionCronJob renders the CronJob for one schedule. A tick never
// retries in place (backoffLimit 0): the next tick is the retry, and a failed
// Job stays in the history. The Pod holds no credential, like a Job's.
func buildFunctionCronJob(fn *paasv1beta1.Function, sched paasv1beta1.FunctionSchedule, invokerImage string) *batchv1.CronJob {
	headers, err := json.Marshal(sched.Headers)
	if err != nil {
		// A map[string]string always marshals.
		panic("orchestrator: marshalling schedule headers: " + err.Error())
	}
	labels := scheduleLabels(fn, sched.Name)
	container := corev1.Container{
		Name:  containerName,
		Image: invokerImage,
		Env: []corev1.EnvVar{
			{Name: invoker.EnvURL, Value: functionInternalURL(fn, sched.Path)},
			{Name: invoker.EnvMethod, Value: sched.Method},
			{Name: invoker.EnvHeaders, Value: string(headers)},
			{Name: invoker.EnvBody, Value: sched.Body},
			{Name: invoker.EnvTimeoutSeconds, Value: strconv.Itoa(int(fn.Spec.TimeoutSeconds))},
		},
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("16Mi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi")},
		},
		SecurityContext: isolatedContainerSecurityContext(),
	}
	container.SecurityContext.RunAsUser = new(int64(functionRunAsUser))
	return &batchv1.CronJob{
		Name: scheduleCronJobName(fn, sched.Name), Namespace: fn.Namespace, Labels: labels, OwnerReferences: functionOwner(fn),
		Spec: batchv1.CronJobSpec{
			Schedule:                   sched.Cron,
			TimeZone:                   new(cronTimeZone),
			ConcurrencyPolicy:          batchv1.ForbidConcurrent,
			StartingDeadlineSeconds:    new(scheduleStartingDeadlineSeconds),
			SuccessfulJobsHistoryLimit: new(jobHistoryLimit),
			FailedJobsHistoryLimit:     new(jobHistoryLimit),
			JobTemplate: batchv1.JobTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: batchv1.JobSpec{
					BackoffLimit:          new(int32(0)),
					ActiveDeadlineSeconds: new(int64(fn.Spec.TimeoutSeconds) + scheduleDeadlineSlackSeconds),
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: labels},
						Spec: corev1.PodSpec{
							RestartPolicy:                corev1.RestartPolicyNever,
							RuntimeClassName:             new(runtimeClassGVisor),
							AutomountServiceAccountToken: new(false),
							SecurityContext:              isolatedPodSecurityContext(),
							Containers:                   []corev1.Container{container},
						},
					},
				},
			},
		},
	}
}

// ensureSchedules brings the Function's CronJobs in line with its schedules.
// Nothing is scheduled before a Version is active (there is nothing to call) or
// without an invoker image (nothing could run); CronJobs the Function owns that
// are no longer wanted are deleted.
func (r *FunctionReconciler) ensureSchedules(ctx context.Context, fn *paasv1beta1.Function, suspended bool) error {
	desired := map[string]*batchv1.CronJob{}
	// A suspended Environment schedules nothing (DES-20): the CronJobs are removed and come
	// back on resume, as they do for a Function without a Version.
	if !suspended && fn.Spec.ActiveVersionRef != "" && r.Config.FunctionInvokerImage != "" {
		for _, sched := range fn.Spec.Schedules {
			cron := buildFunctionCronJob(fn, sched, r.Config.FunctionInvokerImage)
			desired[cron.Name] = cron
		}
	}
	var existing batchv1.CronJobList
	if err := r.List(ctx, &existing, client.InNamespace(fn.Namespace),
		client.MatchingLabels{paasv1beta1.LabelFunctionID: fn.Name}, client.HasLabels{paasv1beta1.LabelFunctionSchedule}); err != nil {
		return err
	}
	for i := range existing.Items {
		cron := &existing.Items[i]
		if _, wanted := desired[cron.Name]; wanted || !metav1.IsControlledBy(cron, fn) {
			continue
		}
		if err := client.IgnoreNotFound(r.Delete(ctx, cron)); err != nil {
			return err
		}
	}
	for _, cron := range desired {
		err := ensureObject(ctx, r.Client, cron, desiredHash(cron.Spec), func(live, want client.Object) {
			l, w := live.(*batchv1.CronJob), want.(*batchv1.CronJob)
			l.Spec = w.Spec
			l.Labels = mergeLabels(l.Labels, w.Labels)
		})
		if err != nil {
			return err
		}
	}
	return nil
}
