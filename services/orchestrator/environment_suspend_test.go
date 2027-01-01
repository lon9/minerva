package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// setEnvironmentSuspended creates or updates the Environment CR named after the harness Namespace.
func (h *harness) setEnvironmentSuspended(v bool) {
	h.t.Helper()
	setEnvironmentSuspended(h.t, h.c, v)
}

func setEnvironmentSuspended(t *testing.T, c client.Client, v bool) {
	t.Helper()
	ctx := context.Background()
	var env paasv1beta1.Environment
	if err := c.Get(ctx, types.NamespacedName{Name: testNS}, &env); err != nil {
		env = paasv1beta1.Environment{
			ObjectMeta: metav1.ObjectMeta{Name: testNS},
			Spec:       paasv1beta1.EnvironmentSpec{ProjectID: "p1", EnvironmentID: "e1", Suspended: v},
		}
		require.NoError(t, c.Create(ctx, &env))
		return
	}
	env.Spec.Suspended = v
	require.NoError(t, c.Update(ctx, &env))
}

func TestJobReconciler_suspendedEnvironmentSuspendsTheCronJobAndResumeRestoresIt(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "*/5 * * * *" }), imageBuild())
	h.reconcile()
	var cj batchv1.CronJob
	require.True(t, h.exists(&cj, testJobName))
	require.False(t, cj.Spec.Suspend != nil && *cj.Spec.Suspend)

	// Act: suspend, then resume
	setEnvironmentSuspended(t, h.c, true)
	h.reconcile()
	require.True(t, h.exists(&cj, testJobName))
	suspended := cj.Spec.Suspend != nil && *cj.Spec.Suspend
	setEnvironmentSuspended(t, h.c, false)
	h.reconcile()
	require.True(t, h.exists(&cj, testJobName))

	// Assert
	require.True(t, suspended, "the CronJob must stop while the Environment is suspended")
	require.False(t, cj.Spec.Suspend != nil && *cj.Spec.Suspend, "the CronJob must run again after the resume")
}

func TestJobReconciler_suspendedEnvironmentHoldsManualRunsBack(t *testing.T) {
	// Arrange
	h := newJobHarness(t, testJob(nil), imageBuild())
	requestRun(t, h, testRunID)
	setEnvironmentSuspended(t, h.c, true)

	// Act
	h.reconcile()

	// Assert: no batch Job, and the request waits (it expires on its own TTL)
	var run batchv1.Job
	require.False(t, h.exists(&run, paasv1beta1.JobRunName(testJobName, testRunID)))
	require.NotEmpty(t, paasv1beta1.JobRunRequests(h.job().Annotations))
}

func TestFunctionReconciler_suspendedEnvironmentClosesTheRouteAndDropsTheSchedules(t *testing.T) {
	// Arrange: a served Function with a schedule
	h := newFnHarness(t, servingFunction(paasv1beta1.FunctionAuthPublic, revisionService(fnVerA))...)
	h.withSchedules(scheduleFixture("nightly"))
	h.reachReady(fnVerA)
	_, routed := h.object(TraefikIngressRouteGVK, fnName)
	require.True(t, routed)
	require.Len(t, h.cronJobs(), 1)

	// Act
	setEnvironmentSuspended(t, h.c, true)
	h.reconcile()

	// Assert
	_, routed = h.object(TraefikIngressRouteGVK, fnName)
	require.False(t, routed)
	require.Empty(t, h.cronJobs())

	// Act: resume
	setEnvironmentSuspended(t, h.c, false)
	h.reconcile()

	// Assert
	_, routed = h.object(TraefikIngressRouteGVK, fnName)
	require.True(t, routed)
	require.Len(t, h.cronJobs(), 1)
}

func TestApplicationReconciler_suspendedEnvironmentScalesTheDeploymentToZero(t *testing.T) {
	// Arrange: a live Application the user never suspended
	h := liveHarness(t, false, nil, nil)
	require.Equal(t, int32(1), *h.deployment(testAppName).Spec.Replicas)

	// Act
	h.setEnvironmentSuspended(true)
	h.reconcile()

	// Assert: stopped and reported as Suspended, without touching the Application's own spec
	require.Equal(t, int32(0), *h.deployment(testAppName).Spec.Replicas)
	app := h.app()
	require.False(t, app.Spec.Suspended)
	cond := apimeta.FindStatusCondition(app.Status.Conditions, paasv1beta1.ConditionSuspended)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
}

func TestApplicationReconciler_resumedEnvironmentRestoresTheApplication(t *testing.T) {
	// Arrange
	h := liveHarness(t, false, nil, nil)
	h.setEnvironmentSuspended(true)
	h.reconcile()

	// Act
	h.setEnvironmentSuspended(false)
	h.reconcile()

	// Assert
	require.Equal(t, int32(1), *h.deployment(testAppName).Spec.Replicas)
	require.Nil(t, apimeta.FindStatusCondition(h.app().Status.Conditions, paasv1beta1.ConditionSuspended))
}

func TestApplicationReconciler_resumedEnvironmentKeepsAnApplicationTheUserSuspended(t *testing.T) {
	// Arrange: the user suspended the Application before the Environment was suspended
	h := liveHarness(t, false, nil, nil)
	h.setSuspended(true)
	h.setEnvironmentSuspended(true)
	h.reconcile()

	// Act
	h.setEnvironmentSuspended(false)
	h.reconcile()

	// Assert
	require.Equal(t, int32(0), *h.deployment(testAppName).Spec.Replicas)
}
