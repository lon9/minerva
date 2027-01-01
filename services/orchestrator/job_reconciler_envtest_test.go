package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/managedlabel"
)

// TestJobReconciler_realAPIServerAcceptsTheCronJobAndTheManualRun checks what a
// fake client cannot: that the apiserver validates the rendered CronJob and
// batch/v1 Job (schedule, timeZone, restartPolicy, deadlines) and the Job CRD's
// status subresource and finalizer-less ownership.
func TestJobReconciler_realAPIServerAcceptsTheCronJobAndTheManualRun(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	ctx := context.Background()
	build := &paasv1beta1.Build{
		Name: buildID, Namespace: "default",
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "web"},
			Source:      paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: testImage},
		},
	}
	require.NoError(t, c.Create(ctx, build))
	build.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: testImage}
	require.NoError(t, c.Status().Update(ctx, build))
	job := testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "*/5 0-6 * * 1-5" })
	job.Namespace, job.UID, job.Generation = "default", "", 0
	require.NoError(t, c.Create(ctx, job))
	job.Annotations = map[string]string{paasv1beta1.JobRunAnnotation(testRunID): time.Now().UTC().Format(time.RFC3339)}
	require.NoError(t, c.Update(ctx, job))

	// Act
	r := &JobReconciler{Client: c}
	_, err := r.Reconcile(ctx, reconcile.Request{Namespace: "default", Name: testJobName})

	// Assert
	require.NoError(t, err)
	var cron batchv1.CronJob
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: "default", Name: testJobName}, &cron))
	var run batchv1.Job
	require.NoError(t, c.Get(ctx, types.NamespacedName{Namespace: "default", Name: paasv1beta1.JobRunName(testJobName, testRunID)}, &run))
	var got paasv1beta1.Job
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(job), &got))
	require.Empty(t, paasv1beta1.JobRunRequests(got.Annotations))
	require.True(t, apimeta.IsStatusConditionTrue(got.Status.Conditions, paasv1beta1.ConditionJobReady))
}

// TestJobReconciler_reconcileKeepsTheManagedByMarkOnTheJob checks, against a real
// apiserver, that the reconciler's own Patch of the Job (clearing a consumed run
// request) does not drop the declarative-apply mark in metadata.labels.
func TestJobReconciler_reconcileKeepsTheManagedByMarkOnTheJob(t *testing.T) {
	// Arrange
	c := startEnvtest(t)
	ctx := context.Background()
	build := &paasv1beta1.Build{
		Name: buildID, Namespace: "default",
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "web"},
			Source:      paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceImage, ExistingImage: testImage},
		},
	}
	require.NoError(t, c.Create(ctx, build))
	build.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: testImage}
	require.NoError(t, c.Status().Update(ctx, build))
	job := testJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "*/5 * * * *" })
	job.Namespace, job.UID, job.Generation = "default", "", 0
	job.Labels = map[string]string{managedlabel.Key: "project-p1"}
	require.NoError(t, c.Create(ctx, job))
	job.Annotations = map[string]string{paasv1beta1.JobRunAnnotation(testRunID): time.Now().UTC().Format(time.RFC3339)}
	require.NoError(t, c.Update(ctx, job))

	// Act
	r := &JobReconciler{Client: c}
	_, err := r.Reconcile(ctx, reconcile.Request{Namespace: "default", Name: testJobName})

	// Assert
	require.NoError(t, err)
	var got paasv1beta1.Job
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(job), &got))
	require.Empty(t, paasv1beta1.JobRunRequests(got.Annotations))
	require.Equal(t, "project-p1", got.Labels[managedlabel.Key])
}
