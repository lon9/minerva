package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/application"
)

func pendingRuns(t *testing.T, c client.Client) []string {
	t.Helper()
	var job paasv1beta1.Job
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testJobID}, &job))
	return paasv1beta1.JobRunRequests(job.Annotations)
}

func TestJobService_RunJob_SameRequestIDRequestsOneRun(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil))
	s := newJobService(c)

	first, err1 := s.RunJob(context.Background(), testProject, testEnvID, testJobID, "req-1")
	second, err2 := s.RunJob(context.Background(), testProject, testEnvID, testJobID, "req-1")
	other, err3 := s.RunJob(context.Background(), testProject, testEnvID, testJobID, "req-2")

	require.NoError(t, err1)
	require.NoError(t, err2)
	require.NoError(t, err3)
	require.Equal(t, first, second)
	require.NotEqual(t, first, other)
	require.Len(t, pendingRuns(t, c), 2)
}

func TestJobService_RunJob_RetryAfterTheRunStartedRequestsNoNewRun(t *testing.T) {
	// Arrange: run the request once to learn its name, then stand in for the Orchestrator,
	// which starts the batch/v1 Job and drops the annotation.
	probe := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil))
	name, err := newJobService(probe).RunJob(context.Background(), testProject, testEnvID, testJobID, "req-1")
	require.NoError(t, err)
	started := batchRun(name, paasv1beta1.JobTriggerManual, time.Now(), func(*batchv1.Job) {})
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil), started)

	// Act
	retried, err := newJobService(c).RunJob(context.Background(), testProject, testEnvID, testJobID, "req-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, name, retried)
	require.Empty(t, pendingRuns(t, c))
}

func TestJobService_RunJob_RetrySucceedsAtTheRunLimit(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil))
	s := newJobService(c)
	first, err := s.RunJob(context.Background(), testProject, testEnvID, testJobID, "req-1")
	require.NoError(t, err)
	for {
		if _, err := s.RunJob(context.Background(), testProject, testEnvID, testJobID, ""); err != nil {
			require.ErrorIs(t, err, application.ErrTooManyRuns)
			break
		}
	}

	retried, err := s.RunJob(context.Background(), testProject, testEnvID, testJobID, "req-1")

	require.NoError(t, err)
	require.Equal(t, first, retried)
}

func TestJobService_RunJob_RejectsATooLongRequestID(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil))

	_, err := newJobService(c).RunJob(context.Background(), testProject, testEnvID, testJobID, strings.Repeat("r", 129))

	require.ErrorIs(t, err, application.ErrInvalidArgument)
	require.Empty(t, pendingRuns(t, c))
}

// application-admin may list batch/v1 Jobs but not get one (workload-rbac), so the lookup of
// an earlier run must not need get.
func TestJobService_RunJob_WithARequestIDNeedsNoGetOnBatchJobs(t *testing.T) {
	base := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil))
	noGet := interceptor.NewClient(base.(client.WithWatch), interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*batchv1.Job); ok {
				return errors.New("forbidden: cannot get resource jobs in API group batch")
			}
			return c.Get(ctx, key, obj, opts...)
		},
	})

	_, err := newJobService(noGet).RunJob(context.Background(), testProject, testEnvID, testJobID, "req-1")

	require.NoError(t, err)
}
