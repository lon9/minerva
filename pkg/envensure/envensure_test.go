package envensure_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
)

const (
	testProject = "proj-1"
	testEnvID   = "env-uuid-1"
	testNS      = "env-env-uuid-1"
)

type fakeDirectory struct {
	envs map[string]envensure.Info
	err  error
}

func (f *fakeDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	if f.err != nil {
		return envensure.Info{}, f.err
	}
	info, ok := f.envs[projectID+"/"+environmentID]
	if !ok {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return info, nil
}

func newDirectory() *fakeDirectory {
	return &fakeDirectory{envs: map[string]envensure.Info{
		testProject + "/" + testEnvID: {ID: testEnvID, ProjectID: testProject, Name: "Production"},
	}}
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}).Build()
}

func environment(projectID string, ready bool) *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		Name: testNS,
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: testEnvID},
	}
	if ready {
		apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	}
	return env
}

func TestEnsure_CreatesEnvironmentCRDAndReportsNamespaceNotReady(t *testing.T) {
	// Arrange
	c := newClient(t)
	e := envensure.New(c, newDirectory())

	// Act
	err := e.Ensure(context.Background(), testProject, testEnvID)

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
	require.Equal(t, "Pending", notReady.Reason)
	var env paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &env))
	require.Equal(t, testProject, env.Spec.ProjectID)
	require.Equal(t, testProject, env.Labels[paasv1beta1.LabelProjectID])
	require.Empty(t, env.Annotations)
}

func TestEnsure_SucceedsWhenNamespaceIsReady(t *testing.T) {
	e := envensure.New(newClient(t, environment(testProject, true)), newDirectory())

	require.NoError(t, e.Ensure(context.Background(), testProject, testEnvID))
}

func TestEnsure_ReportsConditionReasonWhenNamespaceIsNotReady(t *testing.T) {
	// Arrange
	env := environment(testProject, false)
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionFalse, Reason: "QuotaFailed", Message: "boom"})
	e := envensure.New(newClient(t, env), newDirectory())

	// Act
	err := e.Ensure(context.Background(), testProject, testEnvID)

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
	require.Equal(t, "QuotaFailed", notReady.Reason)
	require.Equal(t, "boom", notReady.Message)
}

func TestEnsure_ReturnsEnvironmentNotFoundWhenProjectServiceDoesNotKnowIt(t *testing.T) {
	e := envensure.New(newClient(t), &fakeDirectory{})

	err := e.Ensure(context.Background(), testProject, testEnvID)

	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestEnsure_RejectsEnvironmentCRDOfAnotherProject(t *testing.T) {
	e := envensure.New(newClient(t, environment("other", true)), newDirectory())

	err := e.Ensure(context.Background(), testProject, testEnvID)

	require.ErrorIs(t, err, envensure.ErrProjectMismatch)
}

func TestExisting_DistinguishesMissingAndForeignCRDs(t *testing.T) {
	// Arrange
	missing := envensure.New(newClient(t), newDirectory())
	foreign := envensure.New(newClient(t, environment("other", true)), newDirectory())
	owned := envensure.New(newClient(t, environment(testProject, true)), newDirectory())

	// Act / Assert
	_, err := missing.Existing(context.Background(), testProject, testEnvID)
	require.ErrorIs(t, err, envensure.ErrCRDMissing)
	_, err = foreign.Existing(context.Background(), testProject, testEnvID)
	require.ErrorIs(t, err, envensure.ErrProjectMismatch)
	env, err := owned.Existing(context.Background(), testProject, testEnvID)
	require.NoError(t, err)
	require.Equal(t, testNS, env.Name)
}

func TestListScope(t *testing.T) {
	boom := errors.New("project service down")
	tests := []struct {
		name       string
		objs       []client.Object
		dir        *fakeDirectory
		wantExists bool
		wantErr    error
	}{
		{name: "returns true when the Environment CRD exists", objs: []client.Object{environment(testProject, true)}, dir: newDirectory(), wantExists: true},
		{name: "returns false without error when the environment exists but has no CRD yet", dir: newDirectory()},
		{name: "returns NotFound when neither the CRD nor the environment exists", dir: &fakeDirectory{}, wantErr: envensure.ErrEnvironmentNotFound},
		{name: "returns NotFound when the CRD belongs to another project", objs: []client.Object{environment("other", true)}, dir: newDirectory(), wantErr: envensure.ErrEnvironmentNotFound},
		{name: "propagates a Project Service failure instead of reporting empty", dir: &fakeDirectory{err: boom}, wantErr: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			e := envensure.New(newClient(t, tt.objs...), tt.dir)

			// Act
			exists, err := e.ListScope(context.Background(), testProject, testEnvID)

			// Assert
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantExists, exists)
		})
	}
}

func TestSetSuspended_WritesTheFlagAndIsIdempotent(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true))
	e := envensure.New(c, newDirectory())

	// Act
	require.NoError(t, e.SetSuspended(context.Background(), testProject, testEnvID, true))
	require.NoError(t, e.SetSuspended(context.Background(), testProject, testEnvID, true))

	// Assert
	var env paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &env))
	require.True(t, env.Spec.Suspended)

	// Act: resume
	require.NoError(t, e.SetSuspended(context.Background(), testProject, testEnvID, false))
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &env))
	require.False(t, env.Spec.Suspended)
}

func TestSetSuspended_WithoutACRDHasNothingToStop(t *testing.T) {
	// Arrange: the Environment was never bootstrapped, so no workload exists
	c := newClient(t)
	e := envensure.New(c, newDirectory())

	// Act
	err := e.SetSuspended(context.Background(), testProject, testEnvID, true)

	// Assert: no error, and no CRD is created
	require.NoError(t, err)
	var env paasv1beta1.Environment
	require.True(t, apierrors.IsNotFound(c.Get(context.Background(), types.NamespacedName{Name: testNS}, &env)))
}

func TestSetSuspended_RefusesAnEnvironmentOfAnotherProject(t *testing.T) {
	// Arrange
	c := newClient(t, environment("proj-other", true))
	e := envensure.New(c, newDirectory())

	// Act
	err := e.SetSuspended(context.Background(), testProject, testEnvID, true)

	// Assert
	require.ErrorIs(t, err, envensure.ErrProjectMismatch)
}
