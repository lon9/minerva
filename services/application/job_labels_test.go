package application_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/managedlabel"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

func storedJob(t *testing.T, c client.Client) *paasv1beta1.Job {
	t.Helper()
	var j paasv1beta1.Job
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testJobID}, &j))
	return &j
}

func TestJobService_CreateJob_StoresTheManagedByLabelBesideTheInternalLabels(t *testing.T) {
	c := newClient(t, baseJobObjects()...)
	in := jobInput(nil)
	in.Labels = managedByStackA

	job, err := newJobService(c).CreateJob(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, "stack-a", job.Labels[managedlabel.Key])
	require.Equal(t, testProject, job.Labels[paasv1beta1.LabelProjectID])
}

func TestJobService_CreateJob_RejectsAnyOtherLabelKeyAndCreatesNothing(t *testing.T) {
	c := newClient(t, baseJobObjects()...)
	s := newJobService(c)
	in := jobInput(nil)
	in.Labels = map[string]string{"team": "x"}

	_, err := s.CreateJob(context.Background(), in)

	require.ErrorIs(t, err, application.ErrInvalidArgument)
	jobs, _, err := s.ListJobs(context.Background(), testProject, testEnvID, "", 10, "")
	require.NoError(t, err)
	require.Empty(t, jobs)
}

func TestJobService_UpdateJob_SetsLabelsAndKeepsTheSettingsAndInternalLabels(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, func(s *paasv1beta1.JobSpec) { s.Schedule = "0 1 * * *" }))

	got, err := updateJob(t, newJobService(c), context.Background(), jobUpdate(&applicationv1.JobSettings{}, "labels"))
	require.NoError(t, err)
	require.Empty(t, got.Labels[managedlabel.Key], "an empty resource clears the label")

	labeled, err := updateJob(t, newJobService(c), context.Background(), func() application.JobUpdateInput {
		in := jobUpdate(&applicationv1.JobSettings{}, "labels")
		in.Resource.Labels = managedByStackA
		return in
	}())

	require.NoError(t, err)
	require.Equal(t, "stack-a", labeled.Labels[managedlabel.Key])
	stored := storedJob(t, c)
	require.Equal(t, "stack-a", stored.Labels[managedlabel.Key])
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "0 1 * * *", stored.Spec.Schedule, "the settings are untouched")
}

func TestJobService_UpdateJob_ASettingsMaskKeepsTheManagedByLabel(t *testing.T) {
	existing := existingJob(testJobID, nil)
	existing.Labels[managedlabel.Key] = "stack-a"
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existing)

	_, err := updateJob(t, newJobService(c), context.Background(), jobUpdate(&applicationv1.JobSettings{BackoffLimit: 1}, "settings.backoff_limit"))

	require.NoError(t, err)
	require.Equal(t, "stack-a", storedJob(t, c).Labels[managedlabel.Key])
}

func TestJobService_UpdateJob_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existingJob(testJobID, nil))
	in := jobUpdate(&applicationv1.JobSettings{}, "labels")
	in.Resource.Labels = map[string]string{"team": "x"}

	_, err := updateJob(t, newJobService(c), context.Background(), in)

	require.ErrorIs(t, err, application.ErrInvalidArgument)
	require.NotContains(t, storedJob(t, c).Labels, "team")
}

func TestJobService_UpdateJob_AnEmptyLabelsMaskRemovesTheManagedByLabelOnly(t *testing.T) {
	existing := existingJob(testJobID, nil)
	existing.Labels[managedlabel.Key] = "stack-a"
	c := newClient(t, readyEnvironment(testProject), succeededBuild(), existing)

	_, err := updateJob(t, newJobService(c), context.Background(), jobUpdate(&applicationv1.JobSettings{}, "labels"))

	require.NoError(t, err)
	stored := storedJob(t, c)
	require.NotContains(t, stored.Labels, managedlabel.Key)
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
}
