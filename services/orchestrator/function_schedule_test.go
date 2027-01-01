package orchestrator

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const testInvokerImage = "registry.example/function-invoker:v1"

func scheduleFixture(name string) paasv1beta1.FunctionSchedule {
	return paasv1beta1.FunctionSchedule{
		Name: name, Cron: "*/5 * * * *", Method: "POST", Path: "/tick",
		Headers: map[string]string{"X-Source": "cron"}, Body: `{"n":1}`,
	}
}

func (h *fnHarness) withSchedules(schedules ...paasv1beta1.FunctionSchedule) {
	h.t.Helper()
	h.cfg.FunctionInvokerImage = testInvokerImage
	fn := h.function()
	fn.Spec.Schedules = schedules
	require.NoError(h.t, h.c.Update(context.Background(), fn))
}

func (h *fnHarness) cronJobs() []batchv1.CronJob {
	h.t.Helper()
	var list batchv1.CronJobList
	require.NoError(h.t, h.c.List(context.Background(), &list, client.InNamespace(fnNamespace)))
	return list.Items
}

func envValue(c corev1.Container, name string) string {
	for _, e := range c.Env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}

func TestFunctionReconciler_createsOneCronJobPerScheduleOfADeployedFunction(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.withSchedules(scheduleFixture("nightly"), scheduleFixture("hourly"))

	h.reconcile()

	crons := h.cronJobs()
	require.Len(t, crons, 2)
	byName := map[string]batchv1.CronJob{}
	for _, c := range crons {
		byName[c.Labels[paasv1beta1.LabelFunctionSchedule]] = c
	}
	cron := byName["nightly"]
	require.Equal(t, "*/5 * * * *", cron.Spec.Schedule)
	require.Equal(t, "Etc/UTC", *cron.Spec.TimeZone)
	require.Equal(t, batchv1.ForbidConcurrent, cron.Spec.ConcurrencyPolicy)
	require.NotNil(t, cron.Spec.StartingDeadlineSeconds)
	require.Equal(t, int32(10), *cron.Spec.SuccessfulJobsHistoryLimit)
	require.Equal(t, int32(10), *cron.Spec.FailedJobsHistoryLimit)
	require.Equal(t, fnName, cron.Labels[paasv1beta1.LabelFunctionID])
	require.Equal(t, fnName, cron.OwnerReferences[0].Name)
	require.LessOrEqual(t, len(cron.Name), 52, "CronJob names are capped at 52 characters")
}

func TestFunctionReconciler_theCronJobPodCallsTheInternalHostWithTheSchedulesRequest(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.withSchedules(scheduleFixture("nightly"))

	h.reconcile()

	job := h.cronJobs()[0].Spec.JobTemplate
	pod := job.Spec.Template
	require.Equal(t, paasv1beta1.WorkloadKindFunctionSchedule, pod.Labels[paasv1beta1.LabelWorkloadKind])
	require.Equal(t, fnName, pod.Labels[paasv1beta1.LabelWorkloadID])
	require.Equal(t, corev1.RestartPolicyNever, pod.Spec.RestartPolicy)
	require.Equal(t, int32(0), *job.Spec.BackoffLimit, "the next tick is the retry")
	require.Equal(t, runtimeClassGVisor, *pod.Spec.RuntimeClassName)
	require.False(t, *pod.Spec.AutomountServiceAccountToken)
	c := pod.Spec.Containers[0]
	require.Equal(t, testInvokerImage, c.Image)
	require.Equal(t, "http://"+fnName+"."+fnNamespace+".svc/tick", envValue(c, "FUNCTION_INVOKE_URL"))
	require.Equal(t, "POST", envValue(c, "FUNCTION_INVOKE_METHOD"))
	require.Equal(t, `{"n":1}`, envValue(c, "FUNCTION_INVOKE_BODY"))
	require.Equal(t, "60", envValue(c, "FUNCTION_INVOKE_TIMEOUT_SECONDS"), "the Function's own request timeout")
	var headers map[string]string
	require.NoError(t, json.Unmarshal([]byte(envValue(c, "FUNCTION_INVOKE_HEADERS")), &headers))
	require.Equal(t, map[string]string{"X-Source": "cron"}, headers)
	require.NotEmpty(t, c.Resources.Limits, "a tenant namespace's ResourceQuota requires limits")
	require.NotEmpty(t, c.Resources.Requests)
	require.True(t, *c.SecurityContext.RunAsNonRoot)
}

func TestFunctionReconciler_updatesACronJobWhenTheScheduleChangesAndRemovesDroppedOnes(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.withSchedules(scheduleFixture("nightly"), scheduleFixture("hourly"))
	h.reconcile()
	changed := scheduleFixture("nightly")
	changed.Cron = "0 3 * * *"
	h.withSchedules(changed)

	h.reconcile()

	crons := h.cronJobs()
	require.Len(t, crons, 1)
	require.Equal(t, "nightly", crons[0].Labels[paasv1beta1.LabelFunctionSchedule])
	require.Equal(t, "0 3 * * *", crons[0].Spec.Schedule)
}

func TestFunctionReconciler_removesCronJobsWhenNoVersionIsActive(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.withSchedules(scheduleFixture("nightly"))
	h.reconcile()
	require.Len(t, h.cronJobs(), 1)
	fn := h.function()
	fn.Spec.ActiveVersionRef = ""
	require.NoError(t, h.c.Update(context.Background(), fn))

	h.reconcile()

	require.Empty(t, h.cronJobs(), "a schedule has nothing to call before a Version is active")
}

func TestFunctionReconciler_skipsSchedulesWhenNoInvokerImageIsConfigured(t *testing.T) {
	h := newFnHarness(t, fnObjects(fnVerA)...)
	h.withSchedules(scheduleFixture("nightly"))
	h.cfg.FunctionInvokerImage = ""

	h.reconcile()

	require.Empty(t, h.cronJobs())
}

func TestFunctionReconciler_leavesOtherWorkloadsCronJobsAlone(t *testing.T) {
	other := &batchv1.CronJob{Name: "someone-elses", Namespace: fnNamespace}
	h := newFnHarness(t, append(fnObjects(fnVerA), other)...)
	h.withSchedules()
	h.withSchedules(scheduleFixture("nightly"))
	h.reconcile()
	h.withSchedules()

	h.reconcile()

	var got batchv1.CronJob
	require.NoError(t, h.c.Get(context.Background(), client.ObjectKeyFromObject(other), &got))
	require.Empty(t, h.cronJobs()[0].Labels[paasv1beta1.LabelFunctionSchedule])
}
