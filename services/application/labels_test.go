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

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func storedApplication(t *testing.T, c client.Client, name string) *paasv1beta1.Application {
	t.Helper()
	var a paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: name}, &a))
	return &a
}

func TestService_CreateApplication_StoresTheManagedByLabelBesideTheInternalLabels(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.Labels = managedByStackA

	app, err := s.CreateApplication(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, "stack-a", app.Labels[managedlabel.Key])
	require.Equal(t, testProject, app.Labels[paasv1beta1.LabelProjectID], "the internal labels stay")
	require.Equal(t, "stack-a", storedApplication(t, c, app.Name).Labels[managedlabel.Key])
}

func TestService_CreateApplication_RejectsAnyOtherLabelKeyAndCreatesNothing(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.Labels = map[string]string{"team": "x"}

	_, err := s.CreateApplication(context.Background(), in)

	require.ErrorIs(t, err, application.ErrInvalidArgument)
	apps, _, err := s.ListApplications(context.Background(), testProject, testEnvID, "", 10, "")
	require.NoError(t, err)
	require.Empty(t, apps)
}

func TestService_UpdateApplication_SetsLabelsAndKeepsTheInternalLabelsAndSettings(t *testing.T) {
	app := existingApplication("app-aaaaaaaaaa", "old")
	c := newClient(t, readyEnvironment(testProject), app)
	s := newService(c, newDirectory())

	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Labels: managedByStackA}, "labels"))

	require.NoError(t, err)
	require.Equal(t, "stack-a", updated.Labels[managedlabel.Key])
	require.Equal(t, testProject, updated.Labels[paasv1beta1.LabelProjectID])
	stored := storedApplication(t, c, "app-aaaaaaaaaa")
	require.Equal(t, "stack-a", stored.Labels[managedlabel.Key])
	require.Equal(t, "old", stored.Spec.DisplayName)
}

func TestService_UpdateApplication_AnEmptyLabelsMaskRemovesTheManagedByLabelOnly(t *testing.T) {
	app := existingApplication("app-aaaaaaaaaa", "old")
	app.Labels[managedlabel.Key] = "stack-a"
	c := newClient(t, readyEnvironment(testProject), app)
	s := newService(c, newDirectory())

	_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{}, "labels"))

	require.NoError(t, err)
	stored := storedApplication(t, c, "app-aaaaaaaaaa")
	require.NotContains(t, stored.Labels, managedlabel.Key)
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
}

func TestService_UpdateApplication_AMaskWithoutLabelsKeepsTheManagedByLabel(t *testing.T) {
	app := existingApplication("app-aaaaaaaaaa", "old")
	app.Labels[managedlabel.Key] = "stack-a"
	c := newClient(t, readyEnvironment(testProject), app)
	s := newService(c, newDirectory())

	_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{DisplayName: "new"}, "display_name"))

	require.NoError(t, err)
	require.Equal(t, "stack-a", storedApplication(t, c, "app-aaaaaaaaaa").Labels[managedlabel.Key])
}

func TestService_UpdateApplication_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	app := existingApplication("app-aaaaaaaaaa", "old")
	c := newClient(t, readyEnvironment(testProject), app)
	s := newService(c, newDirectory())

	_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Labels: map[string]string{"team": "x"}}, "labels"))

	require.ErrorIs(t, err, application.ErrInvalidArgument)
	require.NotContains(t, storedApplication(t, c, "app-aaaaaaaaaa").Labels, "team")
}
