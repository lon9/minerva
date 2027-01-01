package function_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/managedlabel"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/function"
)

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func storedFunction(t *testing.T, c client.Client) *paasv1beta1.Function {
	t.Helper()
	var f paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &f))
	return &f
}

func TestService_CreateFunction_StoresTheManagedByLabelBesideTheInternalLabels(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))
	in := createInput()
	in.Labels = managedByStackA

	fn, err := newService(c).CreateFunction(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, "stack-a", fn.Labels[managedlabel.Key])
	require.Equal(t, testProject, fn.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, fn.Name, fn.Labels[paasv1beta1.LabelFunctionID])
}

func TestService_CreateFunction_RejectsAnyOtherLabelKeyAndCreatesNothing(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c)
	in := createInput()
	in.Labels = map[string]string{"team": "x"}

	_, err := s.CreateFunction(context.Background(), in)

	require.ErrorIs(t, err, function.ErrInvalidArgument)
	fns, _, err := s.ListFunctions(context.Background(), testProject, testEnvID, "", 10, "")
	require.NoError(t, err)
	require.Empty(t, fns)
}

func TestService_UpdateFunction_SetsLabelsAndKeepsTheSettingsAndInternalLabels(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))

	updated, err := updateFunction(t, newService(c), context.Background(),
		updateInput(&functionv1.Function{Labels: managedByStackA}, "labels"))

	require.NoError(t, err)
	require.Equal(t, "stack-a", updated.Labels[managedlabel.Key])
	stored := storedFunction(t, c)
	require.Equal(t, "stack-a", stored.Labels[managedlabel.Key])
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "old", stored.Spec.DisplayName, "the settings are untouched")
}

func TestService_UpdateFunction_AnEmptyLabelsMaskRemovesTheManagedByLabelOnly(t *testing.T) {
	fn := existingFunction(testFunction, "thumbs")
	fn.Labels[managedlabel.Key] = "stack-a"
	c := newClient(t, readyEnvironment(testProject), fn)

	_, err := updateFunction(t, newService(c), context.Background(), updateInput(&functionv1.Function{}, "labels"))

	require.NoError(t, err)
	stored := storedFunction(t, c)
	require.NotContains(t, stored.Labels, managedlabel.Key)
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
}

func TestService_UpdateFunction_ASettingsMaskKeepsTheManagedByLabel(t *testing.T) {
	fn := existingFunction(testFunction, "thumbs")
	fn.Labels[managedlabel.Key] = "stack-a"
	c := newClient(t, readyEnvironment(testProject), fn)

	_, err := updateFunction(t, newService(c), context.Background(),
		updateInput(&functionv1.Function{Settings: &functionv1.FunctionSettings{TimeoutSeconds: 60}}, "settings.timeout_seconds"))

	require.NoError(t, err)
	require.Equal(t, "stack-a", storedFunction(t, c).Labels[managedlabel.Key])
}

func TestService_UpdateFunction_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingFunction(testFunction, "thumbs"))

	_, err := updateFunction(t, newService(c), context.Background(),
		updateInput(&functionv1.Function{Labels: map[string]string{"team": "x"}}, "labels"))

	require.ErrorIs(t, err, function.ErrInvalidArgument)
	require.NotContains(t, storedFunction(t, c).Labels, "team")
}
