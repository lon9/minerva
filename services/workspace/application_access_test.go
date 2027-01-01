package workspace_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/workspace"
)

const (
	testAppID     = "app-aaaaaaaaaa"
	testReleaseID = "rel-aaaaaaaaaa"
)

// accessApp is a Ready worker Application "postgres" whose active Release declares port 5432.
func accessApp(mutate func(*paasv1beta1.Application)) []client.Object {
	app := &paasv1beta1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: testAppID, Namespace: testNS, Labels: map[string]string{
			paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelName: "postgres",
		}},
		Spec: paasv1beta1.ApplicationSpec{Name: "postgres", Kind: paasv1beta1.ApplicationKindWorker, ActiveReleaseRef: testReleaseID},
	}
	apimeta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	rel := &paasv1beta1.Release{ObjectMeta: metav1.ObjectMeta{Name: testReleaseID, Namespace: testNS}}
	rel.Spec.Container.Port = 5432
	if mutate != nil {
		mutate(app)
	}
	return []client.Object{app, rel}
}

func accessInput(app string, ports ...int32) workspace.CreateInput {
	in := createInput()
	in.ApplicationAccess = []workspace.ApplicationAccessInput{{Application: app, Ports: ports}}
	return in
}

func TestCreateWorkspaceOpensTheNamedPortOfAnAvailableApplication(t *testing.T) {
	// Arrange
	f := newFixture(t, accessApp(nil))

	// Act
	ws, err := f.svc.CreateWorkspace(context.Background(), accessInput("postgres", 5432))

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []paasv1beta1.WorkspaceApplicationAccess{{ApplicationRef: testAppID, Name: "postgres", Ports: []int32{5432}}}, ws.Spec.ApplicationAccess)
	assert.Equal(t, paasv1beta1.WorkspaceNetworkNone, ws.Spec.Network, "network is a separate field")
}

func TestCreateWorkspaceRefusesAnApplicationItCannotOpen(t *testing.T) {
	cases := map[string]struct {
		objs  []client.Object
		input workspace.CreateInput
	}{
		"missing":         {nil, accessInput("postgres", 5432)},
		"another project": {accessApp(func(a *paasv1beta1.Application) { a.Labels[paasv1beta1.LabelProjectID] = "other" }), accessInput("postgres", 5432)},
		"not ready": {accessApp(func(a *paasv1beta1.Application) {
			apimeta.SetStatusCondition(&a.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionReady, Status: metav1.ConditionFalse, Reason: "Starting"})
		}), accessInput("postgres", 5432)},
		"no active release": {accessApp(func(a *paasv1beta1.Application) { a.Spec.ActiveReleaseRef = "" }), accessInput("postgres", 5432)},
		"undeclared port":   {accessApp(nil), accessInput("postgres", 6379)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFixture(t, tc.objs)

			// Act
			_, err := f.svc.CreateWorkspace(context.Background(), tc.input)

			// Assert
			require.ErrorIs(t, err, workspace.ErrApplicationUnusable)
			var list paasv1beta1.WorkspaceList
			require.NoError(t, f.kube.List(context.Background(), &list))
			assert.Empty(t, list.Items)
		})
	}
}

func TestCreateWorkspaceRejectsMalformedApplicationAccess(t *testing.T) {
	five := make([]workspace.ApplicationAccessInput, 5)
	for i := range five {
		five[i] = workspace.ApplicationAccessInput{Application: string(rune('a'+i)) + "pp", Ports: []int32{80}}
	}
	cases := map[string][]workspace.ApplicationAccessInput{
		"too many applications": five,
		"no ports":              {{Application: "postgres"}},
		"too many ports":        {{Application: "postgres", Ports: []int32{1, 2, 3, 4, 5}}},
		"port zero":             {{Application: "postgres", Ports: []int32{0}}},
		"port too large":        {{Application: "postgres", Ports: []int32{65536}}},
		"duplicate port":        {{Application: "postgres", Ports: []int32{80, 80}}},
		"duplicate application": {{Application: "postgres", Ports: []int32{80}}, {Application: "postgres", Ports: []int32{81}}},
		"bad name":              {{Application: "Not A Name", Ports: []int32{80}}},
	}
	for name, access := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newFixture(t, accessApp(nil))
			in := createInput()
			in.ApplicationAccess = access

			// Act
			_, err := f.svc.CreateWorkspace(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, workspace.ErrInvalidArgument)
		})
	}
}
