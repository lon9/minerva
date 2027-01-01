package application_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/workloadid"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

const (
	testProject = "proj-1"
	testEnvID   = "env-uuid-1"
	testNS      = "env-env-uuid-1"
)

// fakeEnvironmentDirectory stands in for Project Service's GetEnvironment.
type fakeEnvironmentDirectory struct {
	envs map[string]envensure.Info // key: projectID/environmentID
	err  error
	mu   sync.Mutex // concurrent creates share one directory
	got  []string
}

func (f *fakeEnvironmentDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	f.mu.Lock()
	f.got = append(f.got, projectID+"/"+environmentID)
	f.mu.Unlock()
	if f.err != nil {
		return envensure.Info{}, f.err
	}
	info, ok := f.envs[projectID+"/"+environmentID]
	if !ok {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return info, nil
}

func newDirectory() *fakeEnvironmentDirectory {
	return &fakeEnvironmentDirectory{envs: map[string]envensure.Info{
		testProject + "/" + testEnvID: {ID: testEnvID, ProjectID: testProject, Name: "Production"},
	}}
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Application{}).Build()
}

func readyEnvironment(projectID string) *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		Name: testNS,
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: testEnvID},
	}
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	return env
}

func existingApplication(name, display string) *paasv1beta1.Application {
	return &paasv1beta1.Application{
		Name: name, Namespace: testNS, Labels: map[string]string{paasv1beta1.LabelProjectID: testProject},
		Spec: paasv1beta1.ApplicationSpec{DisplayName: display},
	}
}

// updateInput builds an UpdateApplication input that changes paths of resource.
func updateInput(applicationID string, resource *applicationv1.Application, paths ...string) application.UpdateInput {
	return application.UpdateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, ApplicationID: applicationID,
		Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	}
}

func newService(c client.Client, dir *fakeEnvironmentDirectory) *application.Service {
	return application.NewService(c, dir)
}

func createInput() application.CreateInput {
	return application.CreateInput{ProjectID: testProject, EnvironmentID: testEnvID, DisplayName: "web", Name: "web"}
}

// --- CreateApplication ---

func TestService_CreateApplication_CreatesApplicationInEnvironmentNamespace(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3, Metric: paasv1beta1.ScalingMetricCPU, TargetUtilization: 70}

	// Act
	app, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.True(t, workloadid.Valid(workloadid.Application, app.Name), "name %q", app.Name)
	require.Equal(t, testNS, app.Namespace)
	require.Equal(t, testProject, app.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, app.Labels[paasv1beta1.LabelEnvironmentID])
	var stored paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: app.Name}, &stored))
	require.Equal(t, "web", stored.Spec.DisplayName)
	require.Equal(t, int32(3), stored.Spec.Scaling.MaxReplicas)
}

func TestService_CreateApplication_DefaultsAnEmptyDisplayNameToTheName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.DisplayName = ""

	// Act
	app, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, in.Name, app.Spec.DisplayName)
}

func TestService_CreateApplication_EnsuresEnvironmentCRDAndReportsNamespaceNotReady(t *testing.T) {
	// Arrange: no Environment CRD yet, so the Orchestrator has not created the Namespace.
	c := newClient(t)
	s := newService(c, newDirectory())

	// Act
	_, err := s.CreateApplication(context.Background(), createInput())

	// Assert: the CRD was ensured, and the caller is told to retry.
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
	var env paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &env))
	require.Equal(t, testProject, env.Spec.ProjectID)
	require.Equal(t, testEnvID, env.Spec.EnvironmentID)
	require.Equal(t, testProject, env.Labels[paasv1beta1.LabelProjectID])
	require.Empty(t, env.Annotations)
}

func TestService_CreateApplication_NamespaceNotReadyCarriesConditionReasonAndMessage(t *testing.T) {
	// Arrange
	env := readyEnvironment(testProject)
	env.Status.Conditions = nil
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionFalse, Reason: "QuotaFailed", Message: "boom"})
	s := newService(newClient(t, env), newDirectory())

	// Act
	_, err := s.CreateApplication(context.Background(), createInput())

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err, &notReady)
	require.Equal(t, "QuotaFailed", notReady.Reason)
	require.Equal(t, "boom", notReady.Message)
}

func TestService_CreateApplication_EnvironmentEnsureIsIdempotent(t *testing.T) {
	// Arrange
	c := newClient(t)
	s := newService(c, newDirectory())

	// Act: two attempts before the Orchestrator reconciles.
	_, err1 := s.CreateApplication(context.Background(), createInput())
	_, err2 := s.CreateApplication(context.Background(), createInput())

	// Assert
	var notReady *envensure.NamespaceNotReadyError
	require.ErrorAs(t, err1, &notReady)
	require.ErrorAs(t, err2, &notReady)
	var envs paasv1beta1.EnvironmentList
	require.NoError(t, c.List(context.Background(), &envs))
	require.Len(t, envs.Items, 1)
}

func TestService_CreateApplication_RejectsEnvironmentMissingFromProject(t *testing.T) {
	// Arrange
	c := newClient(t)
	s := newService(c, newDirectory())
	in := createInput()
	in.EnvironmentID = "does-not-exist"

	// Act
	_, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
	var envs paasv1beta1.EnvironmentList
	require.NoError(t, c.List(context.Background(), &envs))
	require.Empty(t, envs.Items, "no Environment CRD must be created for an unknown environment")
}

func TestService_CreateApplication_PropagatesDirectoryFailure(t *testing.T) {
	// Arrange
	dir := newDirectory()
	dir.err = errors.New("project service down")
	s := newService(newClient(t), dir)

	// Act
	_, err := s.CreateApplication(context.Background(), createInput())

	// Assert
	require.ErrorContains(t, err, "project service down")
	require.NotErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestService_CreateApplication_RejectsExistingEnvironmentCRDOfAnotherProject(t *testing.T) {
	// Arrange: the CRD claims a different project than Project Service does.
	s := newService(newClient(t, readyEnvironment("other-project")), newDirectory())

	// Act
	_, err := s.CreateApplication(context.Background(), createInput())

	// Assert
	require.ErrorIs(t, err, envensure.ErrProjectMismatch)
}

func TestService_CreateApplication_RejectsInvalidInput(t *testing.T) {
	cases := map[string]func(*application.CreateInput){
		"display name too long": func(in *application.CreateInput) { in.DisplayName = string(make([]byte, 129)) },
		"empty name":            func(in *application.CreateInput) { in.Name = "" },
		"unknown kind":          func(in *application.CreateInput) { in.Kind = "cron" },
		"worker without a name": func(in *application.CreateInput) {
			in.Kind = paasv1beta1.ApplicationKindWorker
			in.Name = ""
		},
		"min above max": func(in *application.CreateInput) {
			in.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 4, MaxReplicas: 2}
		},
		"zero min replicas": func(in *application.CreateInput) {
			in.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 0, MaxReplicas: 2}
		},
		"utilization over 100": func(in *application.CreateInput) {
			in.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 2, TargetUtilization: 101}
		},
		"unknown metric": func(in *application.CreateInput) {
			in.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 2, Metric: "custom"}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject))
			in := createInput()
			mutate(&in)

			// Act
			_, err := newService(c, newDirectory()).CreateApplication(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
			var apps paasv1beta1.ApplicationList
			require.NoError(t, c.List(context.Background(), &apps))
			require.Empty(t, apps.Items)
		})
	}
}

func TestService_CreateApplication_DefaultsKindToWeb(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

	app, err := s.CreateApplication(context.Background(), createInput())

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.ApplicationKindWeb, app.Spec.Kind)
	require.NotEmpty(t, app.Labels[paasv1beta1.LabelHostname])
}

func TestService_CreateApplication_WorkerKeepsNameButHasNoHostnameLabel(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.Kind = paasv1beta1.ApplicationKindWorker

	// Act
	app, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	var stored paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: app.Name}, &stored))
	require.Equal(t, paasv1beta1.ApplicationKindWorker, stored.Spec.Kind)
	require.Equal(t, "web", stored.Spec.Name)
	require.NotContains(t, stored.Labels, paasv1beta1.LabelHostname)
}

func TestService_CreateApplication_TwoWorkersWithTheSameNameCollide(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())
	in := createInput()
	in.Kind = paasv1beta1.ApplicationKindWorker

	// Act
	_, err1 := s.CreateApplication(context.Background(), in)
	_, err2 := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err1)
	require.ErrorIs(t, err2, application.ErrNameTaken)
}

func TestService_CreateApplication_WorkerAndWebShareTheNameSpace(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())
	worker := createInput()
	worker.Kind = paasv1beta1.ApplicationKindWorker

	// Act
	_, errWorker := s.CreateApplication(context.Background(), worker)
	_, errWeb := s.CreateApplication(context.Background(), createInput())

	// Assert
	require.NoError(t, errWorker)
	require.ErrorIs(t, errWeb, application.ErrNameTaken)
}

// --- GetApplication ---

func TestService_GetApplication_ReturnsApplication(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())

	// Act
	app, err := s.GetApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "web", app.Spec.DisplayName)
}

func TestService_GetApplication_NotFoundWhenApplicationMissing(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

	_, err := s.GetApplication(context.Background(), testProject, testEnvID, "app-zzzzzzzzzz")

	require.ErrorIs(t, err, application.ErrApplicationNotFound)
}

func TestService_GetApplication_NotFoundWhenEnvironmentBelongsToAnotherProject(t *testing.T) {
	// Arrange: the caller is authorised on testProject but names another project's environment.
	s := newService(newClient(t, readyEnvironment("other-project"), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())

	// Act
	_, err := s.GetApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert: indistinguishable from a missing application, so ids do not leak across projects.
	require.ErrorIs(t, err, application.ErrApplicationNotFound)
}

func TestService_GetApplication_NotFoundWhenEnvironmentCRDMissing(t *testing.T) {
	s := newService(newClient(t), newDirectory())

	_, err := s.GetApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	require.ErrorIs(t, err, application.ErrApplicationNotFound)
}

// --- ListApplications ---

func TestService_ListApplications_PagesInNameOrder(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject),
		existingApplication("app-cccccccccc", "c"), existingApplication("app-aaaaaaaaaa", "a"), existingApplication("app-bbbbbbbbbb", "b")), newDirectory())

	// Act
	page1, next1, err1 := s.ListApplications(context.Background(), testProject, testEnvID, "", 2, "")
	page2, next2, err2 := s.ListApplications(context.Background(), testProject, testEnvID, "", 2, next1)

	// Assert
	require.NoError(t, err1)
	require.NoError(t, err2)
	require.Equal(t, []string{"app-aaaaaaaaaa", "app-bbbbbbbbbb"}, names(page1))
	require.NotEmpty(t, next1)
	require.Equal(t, []string{"app-cccccccccc"}, names(page2))
	require.Empty(t, next2)
}

func TestService_ListApplications_OnlyReturnsTheEnvironmentsNamespace(t *testing.T) {
	// Arrange
	other := existingApplication("app-dddddddddd", "elsewhere")
	other.Namespace = "env-other"
	s := newService(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "a"), other), newDirectory())

	// Act
	page, _, err := s.ListApplications(context.Background(), testProject, testEnvID, "", 10, "")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"app-aaaaaaaaaa"}, names(page))
}

func TestService_ListApplications_EmptyWhenEnvironmentCRDMissing(t *testing.T) {
	// Arrange: an Environment nobody has created an Application in yet has no CRD.
	s := newService(newClient(t), newDirectory())

	// Act
	page, next, err := s.ListApplications(context.Background(), testProject, testEnvID, "", 10, "")

	// Assert
	require.NoError(t, err)
	require.Empty(t, page)
	require.Empty(t, next)
}

func TestService_ListApplications_NotFoundWhenEnvironmentBelongsToAnotherProject(t *testing.T) {
	s := newService(newClient(t, readyEnvironment("other-project")), newDirectory())

	_, _, err := s.ListApplications(context.Background(), testProject, testEnvID, "", 10, "")

	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestService_ListApplications_NotFoundWhenEnvironmentIsUnknownToProjectService(t *testing.T) {
	// Arrange: no CRD, and Project Service does not know the environment (deleted or mistyped ID).
	s := newService(newClient(t), &fakeEnvironmentDirectory{})

	// Act
	_, _, err := s.ListApplications(context.Background(), testProject, testEnvID, "", 10, "")

	// Assert
	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func names(apps []paasv1beta1.Application) []string {
	out := make([]string, len(apps))
	for i, a := range apps {
		out[i] = a.Name
	}
	return out
}

// --- UpdateApplication ---

func TestService_UpdateApplication_ChangesOnlyMaskedFields(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "old")
	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 2}
	app.Spec.ActiveReleaseRef = "rel-aaaaaaaaaa"
	c := newClient(t, readyEnvironment(testProject), app)
	s := newService(c, newDirectory())
	newResources := &applicationv1.ResourceRequirements{Requests: &applicationv1.ResourceQuantities{Cpu: "250m"}}

	// Act
	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{DisplayName: "new", Resources: newResources}, "display_name", "resources"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "new", updated.Spec.DisplayName)
	require.Equal(t, int32(2), updated.Spec.Scaling.MaxReplicas, "scaling is not in the mask, so it must be kept")
	require.Equal(t, "rel-aaaaaaaaaa", updated.Spec.ActiveReleaseRef, "UpdateApplication must not change which Release runs")
	stored := paasv1beta1.Application{}
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "app-aaaaaaaaaa"}, &stored))
	require.Equal(t, "new", stored.Spec.DisplayName)
	require.True(t, stored.Spec.Resources.Requests.Cpu().Equal(resource.MustParse("250m")))
}

func TestService_UpdateApplication_RetriesAConflictCausedByTheOrchestratorWritingTheSameObject(t *testing.T) {
	// Arrange: the first Update loses a race with the Orchestrator's status write
	conflicts := 1
	c := fake.NewClientBuilder().WithScheme(newClient(t).Scheme()).
		WithObjects(readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "old")).
		WithInterceptorFuncs(interceptor.Funcs{Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*paasv1beta1.Application); ok && conflicts > 0 {
				conflicts--
				return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "applications"}, obj.GetName(), nil)
			}
			return cl.Update(ctx, obj, opts...)
		}}).Build()

	// Act: an empty etag asks for an unconditional update
	updated, err := updateApplication(t, newService(c, newDirectory()), context.Background(),
		updateInput("app-aaaaaaaaaa", &applicationv1.Application{DisplayName: "new"}, "display_name"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "new", updated.Spec.DisplayName)
}

func TestService_UpdateApplication_ReportsAConflictThatKeepsHappening(t *testing.T) {
	// Arrange
	c := fake.NewClientBuilder().WithScheme(newClient(t).Scheme()).
		WithObjects(readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "old")).
		WithInterceptorFuncs(interceptor.Funcs{Update: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.UpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Group: "paas.dev", Resource: "applications"}, obj.GetName(), nil)
		}}).Build()

	// Act
	_, err := updateApplication(t, newService(c, newDirectory()), context.Background(),
		updateInput("app-aaaaaaaaaa", &applicationv1.Application{DisplayName: "new"}, "display_name"))

	// Assert
	require.ErrorIs(t, err, application.ErrConflict)
}

func TestService_UpdateApplication_RejectsInvalidScaling(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())

	// Act
	_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Scaling: &applicationv1.ScalingPolicy{MinReplicas: 5, MaxReplicas: 1}}, "scaling"))

	// Assert
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

func TestService_UpdateApplication_NotFoundForUnknownApplication(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

	_, err := updateApplication(t, s, context.Background(), updateInput("app-zzzzzzzzzz", &applicationv1.Application{DisplayName: "x"}, "display_name"))

	require.ErrorIs(t, err, application.ErrApplicationNotFound)
}

func TestService_UpdateApplication_NotFoundWhenEnvironmentBelongsToAnotherProject(t *testing.T) {
	s := newService(newClient(t, readyEnvironment("other-project"), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())

	_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{DisplayName: "x"}, "display_name"))

	require.ErrorIs(t, err, application.ErrApplicationNotFound)
}

// --- SetApplicationSuspended ---

func TestService_SetApplicationSuspended_SuspendsAndResumesWithoutTouchingOtherFields(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.ActiveReleaseRef = "rel-aaaaaaaaaa"
	c := newClient(t, readyEnvironment(testProject), app)
	s := newService(c, newDirectory())
	stored := func() paasv1beta1.Application {
		var got paasv1beta1.Application
		require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "app-aaaaaaaaaa"}, &got))
		return got
	}

	// Act: suspend
	suspended, err := s.SetApplicationSuspended(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa", true)

	// Assert
	require.NoError(t, err)
	require.True(t, suspended.Spec.Suspended)
	require.True(t, stored().Spec.Suspended)
	require.Equal(t, "rel-aaaaaaaaaa", stored().Spec.ActiveReleaseRef, "suspending must not change which Release is active")
	require.Equal(t, "web", stored().Spec.DisplayName)

	// Act: suspending again is a no-op that does not write
	version := stored().ResourceVersion
	_, err = s.SetApplicationSuspended(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa", true)
	require.NoError(t, err)
	require.Equal(t, version, stored().ResourceVersion)

	// Act: resume
	resumed, err := s.SetApplicationSuspended(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa", false)

	// Assert
	require.NoError(t, err)
	require.False(t, resumed.Spec.Suspended)
	require.False(t, stored().Spec.Suspended)
}

func TestService_SetApplicationSuspended_NotFoundForUnknownApplicationOrForeignEnvironment(t *testing.T) {
	cases := map[string]*application.Service{
		"unknown application": newService(newClient(t, readyEnvironment(testProject)), newDirectory()),
		"foreign environment": newService(newClient(t, readyEnvironment("other-project"), existingApplication("app-aaaaaaaaaa", "web")), newDirectory()),
	}
	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := s.SetApplicationSuspended(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa", true)

			require.ErrorIs(t, err, application.ErrApplicationNotFound)
		})
	}
}

func TestService_SetApplicationSuspended_RejectsAMalformedApplicationID(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

	_, err := s.SetApplicationSuspended(context.Background(), testProject, testEnvID, "not-an-id", true)

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

// --- SetAutoActivate ---

func TestService_SetAutoActivate_TogglesTheEnvironmentFlagAndLeavesOtherSpecAlone(t *testing.T) {
	// Arrange
	env := readyEnvironment(testProject)
	env.Spec.Quota = &paasv1beta1.EnvironmentQuota{}
	c := newClient(t, env)
	s := newService(c, newDirectory())
	stored := func() paasv1beta1.Environment {
		var got paasv1beta1.Environment
		require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &got))
		return got
	}

	// Act: enable
	enabled, err := s.SetAutoActivate(context.Background(), testProject, testEnvID, true)

	// Assert
	require.NoError(t, err)
	require.True(t, enabled)
	require.True(t, stored().Spec.AutoActivate)
	require.NotNil(t, stored().Spec.Quota, "other Environment fields must be kept")
	require.Equal(t, testProject, stored().Spec.ProjectID)

	// Act: enabling again does not write
	version := stored().ResourceVersion
	_, err = s.SetAutoActivate(context.Background(), testProject, testEnvID, true)
	require.NoError(t, err)
	require.Equal(t, version, stored().ResourceVersion)

	// Act: disable
	disabled, err := s.SetAutoActivate(context.Background(), testProject, testEnvID, false)

	// Assert
	require.NoError(t, err)
	require.False(t, disabled)
	require.False(t, stored().Spec.AutoActivate)
}

func TestService_SetAutoActivate_CreatesTheEnvironmentCRDEvenBeforeItsNamespaceIsReady(t *testing.T) {
	// Arrange: Project Service knows the environment but no CRD exists yet.
	c := newClient(t)
	s := newService(c, newDirectory())

	// Act
	enabled, err := s.SetAutoActivate(context.Background(), testProject, testEnvID, true)

	// Assert: a flag does not need the Namespace, so it is stored right away.
	require.NoError(t, err)
	require.True(t, enabled)
	var stored paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &stored))
	require.True(t, stored.Spec.AutoActivate)
}

func TestService_SetAutoActivate_NotFoundForAnEnvironmentOfAnotherProject(t *testing.T) {
	s := newService(newClient(t, readyEnvironment("other-project")), newDirectory())

	_, err := s.SetAutoActivate(context.Background(), testProject, testEnvID, true)

	require.Error(t, err)
	require.True(t, errors.Is(err, envensure.ErrEnvironmentNotFound) || errors.Is(err, envensure.ErrProjectMismatch), "got %v", err)
}

func TestService_SetAutoActivate_RejectsEmptyScope(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

	_, err := s.SetAutoActivate(context.Background(), "", testEnvID, true)

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

// --- GetAutoActivate ---

func TestService_GetAutoActivate_ReturnsWhatSetAutoActivateStored(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())

	// Act
	before, errBefore := s.GetAutoActivate(context.Background(), testProject, testEnvID)
	_, errSet := s.SetAutoActivate(context.Background(), testProject, testEnvID, true)
	after, errAfter := s.GetAutoActivate(context.Background(), testProject, testEnvID)

	// Assert
	require.NoError(t, errBefore)
	require.NoError(t, errSet)
	require.NoError(t, errAfter)
	require.False(t, before, "off is the default")
	require.True(t, after)
}

func TestService_GetAutoActivate_IsOffAndCreatesNothingBeforeTheEnvironmentCRDExists(t *testing.T) {
	// Arrange: Project Service knows the environment but no CRD exists yet.
	c := newClient(t)
	s := newService(c, newDirectory())

	// Act
	enabled, err := s.GetAutoActivate(context.Background(), testProject, testEnvID)

	// Assert: a read must not create the CRD.
	require.NoError(t, err)
	require.False(t, enabled)
	var stored paasv1beta1.Environment
	require.True(t, apierrors.IsNotFound(c.Get(context.Background(), types.NamespacedName{Name: testNS}, &stored)))
}

func TestService_GetAutoActivate_NotFoundForAnEnvironmentOfAnotherProject(t *testing.T) {
	s := newService(newClient(t, readyEnvironment("other-project")), newDirectory())

	_, err := s.GetAutoActivate(context.Background(), testProject, testEnvID)

	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestService_GetAutoActivate_RejectsEmptyScope(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

	_, err := s.GetAutoActivate(context.Background(), "", testEnvID)

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

// --- DeleteApplication ---

func TestService_DeleteApplication_RemovesApplicationOnly(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "a"), existingApplication("app-bbbbbbbbbb", "b"))
	s := newService(c, newDirectory())

	// Act
	err := s.DeleteApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.NoError(t, err)
	var apps paasv1beta1.ApplicationList
	require.NoError(t, c.List(context.Background(), &apps, client.InNamespace(testNS)))
	require.Equal(t, []string{"app-bbbbbbbbbb"}, names(apps.Items))
	var env paasv1beta1.Environment
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Name: testNS}, &env), "the Environment CRD must survive an Application deletion")
}

func TestService_DeleteApplication_NotFoundForUnknownApplication(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

	err := s.DeleteApplication(context.Background(), testProject, testEnvID, "app-zzzzzzzzzz")

	require.ErrorIs(t, err, application.ErrApplicationNotFound)
}

func TestService_DeleteApplication_NotFoundWhenEnvironmentBelongsToAnotherProject(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment("other-project"), existingApplication("app-aaaaaaaaaa", "a"))

	// Act
	err := newService(c, newDirectory()).DeleteApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.ErrorIs(t, err, application.ErrApplicationNotFound)
	var apps paasv1beta1.ApplicationList
	require.NoError(t, c.List(context.Background(), &apps))
	require.Len(t, apps.Items, 1, "another project's application must not be deleted")
}

// --- identifier validation: ids become Namespace and object names, so a
// malformed one must be refused up front rather than reach the API server. ---

func TestService_RejectsMalformedIdentifiersBeforeTouchingTheCluster(t *testing.T) {
	ctx := context.Background()
	malformedEnv := []string{"", "UPPER", "has space", "../etc", "env_underscore", string(make([]byte, 60))}
	for _, envID := range malformedEnv {
		t.Run("environment id "+envID, func(t *testing.T) {
			s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

			_, errGet := s.GetApplication(ctx, testProject, envID, "app-aaaaaaaaaa")
			_, _, errList := s.ListApplications(ctx, testProject, envID, "", 10, "")
			_, errCreate := s.CreateApplication(ctx, application.CreateInput{ProjectID: testProject, EnvironmentID: envID, DisplayName: "x", Name: "x"})
			errDelete := s.DeleteApplication(ctx, testProject, envID, "app-aaaaaaaaaa")

			for name, err := range map[string]error{"get": errGet, "list": errList, "create": errCreate, "delete": errDelete} {
				require.ErrorIs(t, err, application.ErrInvalidArgument, name)
			}
		})
	}

	for _, appID := range []string{"", "rel-aaaaaaaaaa", "APP-AAAAAAAAAA", "../x", "app-short"} {
		t.Run("application id "+appID, func(t *testing.T) {
			s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

			_, errGet := s.GetApplication(ctx, testProject, testEnvID, appID)
			_, errUpdate := updateApplication(t, s, ctx, updateInput(appID, &applicationv1.Application{DisplayName: "x"}, "display_name"))
			errDelete := s.DeleteApplication(ctx, testProject, testEnvID, appID)

			for name, err := range map[string]error{"get": errGet, "update": errUpdate, "delete": errDelete} {
				require.ErrorIs(t, err, application.ErrInvalidArgument, name)
			}
		})
	}
}

func TestService_RejectsEmptyProjectID(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())

	_, err := s.GetApplication(context.Background(), "", testEnvID, "app-aaaaaaaaaa")

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

// --- autoBuild and the webhook secret (ADR-0084) ---

// fakeWebhookSecrets stands in for webhook.SecretStore.
type fakeWebhookSecrets struct {
	rotated []string
	deleted []string
	err     error
}

func (f *fakeWebhookSecrets) Rotate(_ context.Context, applicationID string) (string, error) {
	f.rotated = append(f.rotated, applicationID)
	return "secret-" + applicationID, f.err
}

func (f *fakeWebhookSecrets) Delete(_ context.Context, applicationID string) error {
	f.deleted = append(f.deleted, applicationID)
	return f.err
}

func newServiceWithSecrets(c client.Client, secrets application.WebhookSecrets) *application.Service {
	return application.NewService(c, newDirectory(), application.WithWebhookSecrets(secrets))
}

func TestService_UpdateApplication_SetsAutoBuildAndKeepsItWhenNotMasked(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web"))
	s := newService(c, newDirectory())
	autoBuild := &applicationv1.AutoBuildSettings{Enabled: true, Url: "https://git.example.com/acme/app.git", Branch: "main", CredentialRef: "deploy-key"}
	want := paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.com/acme/app.git", Branch: "main", CredentialRef: "deploy-key"}

	// Act
	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{AutoBuild: autoBuild}, "auto_build"))
	renamed, errRename := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{DisplayName: "renamed"}, "display_name"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, want, *updated.Spec.AutoBuild)
	require.NoError(t, errRename)
	require.Equal(t, want, *renamed.Spec.AutoBuild, "an update whose mask omits auto_build must keep it")
}

func TestService_UpdateApplication_RejectsInvalidAutoBuild(t *testing.T) {
	valid := applicationv1.AutoBuildSettings{Enabled: true, Url: "https://git.example.com/acme/app.git", Branch: "main"}
	tests := map[string]func(*applicationv1.AutoBuildSettings){
		"a plain http url":        func(a *applicationv1.AutoBuildSettings) { a.Url = "http://git.example.com/acme/app.git" },
		"a file url":              func(a *applicationv1.AutoBuildSettings) { a.Url = "file:///etc/passwd" },
		"an empty url":            func(a *applicationv1.AutoBuildSettings) { a.Url = "" },
		"an url with a password":  func(a *applicationv1.AutoBuildSettings) { a.Url = "https://user:token@git.example.com/a.git" },
		"an empty branch":         func(a *applicationv1.AutoBuildSettings) { a.Branch = "" },
		"a branch like an option": func(a *applicationv1.AutoBuildSettings) { a.Branch = "--upload-pack=evil" },
		"an unknown builder":      func(a *applicationv1.AutoBuildSettings) { a.Builder = "kaniko" },
		"the CRD's spelling":      func(a *applicationv1.AutoBuildSettings) { a.Builder = "BuildKit" },
		"a malformed credential":  func(a *applicationv1.AutoBuildSettings) { a.CredentialRef = "../other" },
		"a context dir escaping":  func(a *applicationv1.AutoBuildSettings) { a.ContextDir = "../other" },
		"a dockerfile escaping": func(a *applicationv1.AutoBuildSettings) {
			a.Builder = "buildkit"
			a.DockerfilePath = "../Dockerfile"
		},
		"a dockerfile with the default buildpacks": func(a *applicationv1.AutoBuildSettings) { a.DockerfilePath = "Dockerfile" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := newService(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())
			in := &applicationv1.AutoBuildSettings{Enabled: valid.Enabled, Url: valid.Url, Branch: valid.Branch}
			mutate(in)

			// Act
			_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{AutoBuild: in}, "auto_build"))

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
		})
	}
}

func TestService_RotateWebhookSecret_ReturnsTheNewSecretForAnOwnedApplication(t *testing.T) {
	// Arrange
	secrets := &fakeWebhookSecrets{}
	s := newServiceWithSecrets(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web")), secrets)

	// Act
	secret, err := s.RotateWebhookSecret(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "secret-app-aaaaaaaaaa", secret)
	require.Equal(t, []string{"app-aaaaaaaaaa"}, secrets.rotated)
}

func TestService_RotateWebhookSecret_DoesNotTouchSecretsOfApplicationsTheCallerCannotSee(t *testing.T) {
	// Arrange
	secrets := &fakeWebhookSecrets{}
	s := newServiceWithSecrets(newClient(t, readyEnvironment("other-project"), existingApplication("app-aaaaaaaaaa", "web")), secrets)

	// Act
	_, err := s.RotateWebhookSecret(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.ErrorIs(t, err, application.ErrApplicationNotFound)
	require.Empty(t, secrets.rotated)
}

func TestService_RotateWebhookSecret_FailsWhenWebhooksAreNotConfigured(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())

	// Act
	_, err := s.RotateWebhookSecret(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.ErrorIs(t, err, application.ErrWebhookNotConfigured)
}

func TestService_DeleteApplication_AlsoDeletesItsWebhookSecret(t *testing.T) {
	// Arrange
	secrets := &fakeWebhookSecrets{}
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web"))
	s := newServiceWithSecrets(c, secrets)

	// Act
	err := s.DeleteApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"app-aaaaaaaaaa"}, secrets.deleted)
}

// --- access auth (ADR-0122) ---

func TestService_CreateApplication_WebDefaultsAccessAuthToIAM(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())

	// Act
	app, err := s.CreateApplication(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	var stored paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: app.Name}, &stored))
	require.NotNil(t, stored.Spec.Access)
	require.Equal(t, paasv1beta1.ApplicationAuthIAM, stored.Spec.Access.Auth)
}

func TestService_CreateApplication_StoresExplicitPublicAccessAuth(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.AccessAuth = paasv1beta1.ApplicationAuthPublic

	// Act
	app, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.ApplicationAuthPublic, app.Spec.Access.Auth)
}

func TestService_CreateApplication_WorkerHasNoAccessSettings(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())
	in := createInput()
	in.Kind = paasv1beta1.ApplicationKindWorker

	// Act
	app, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Nil(t, app.Spec.Access)
}

func TestService_CreateApplication_RejectsInvalidAccessAuth(t *testing.T) {
	cases := map[string]func(*application.CreateInput){
		"unknown mode": func(in *application.CreateInput) { in.AccessAuth = "BASIC" },
		"worker with a mode": func(in *application.CreateInput) {
			in.Kind = paasv1beta1.ApplicationKindWorker
			in.AccessAuth = paasv1beta1.ApplicationAuthPublic
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())
			in := createInput()
			mutate(&in)

			// Act
			_, err := s.CreateApplication(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
		})
	}
}

func TestService_UpdateApplication_ChangesAccessAuthAndKeepsItWhenNotMasked(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.Access = &paasv1beta1.ApplicationAccess{Auth: paasv1beta1.ApplicationAuthIAM}
	s := newService(newClient(t, readyEnvironment(testProject), app), newDirectory())

	// Act
	renamed, errRename := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{DisplayName: "renamed"}, "display_name"))
	changed, errChange := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{AccessAuth: applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC}, "access_auth"))

	// Assert
	require.NoError(t, errRename)
	require.Equal(t, paasv1beta1.ApplicationAuthIAM, renamed.Spec.Access.Auth, "access_auth is not in the mask, so it must be kept")
	require.NoError(t, errChange)
	require.Equal(t, paasv1beta1.ApplicationAuthPublic, changed.Spec.Access.Auth)
}

func TestService_UpdateApplication_RejectsAccessAuthOnWorker(t *testing.T) {
	// Arrange
	worker := existingApplication("app-aaaaaaaaaa", "w")
	worker.Spec.Kind = paasv1beta1.ApplicationKindWorker
	s := newService(newClient(t, readyEnvironment(testProject), worker), newDirectory())

	// Act
	_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{AccessAuth: applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC}, "access_auth"))

	// Assert
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

// --- UpdateApplication: update_mask, immutable fields, etag (ADR-0130) ---

func TestService_UpdateApplication_RejectsAMaskThatIsEmptyOrNamesAnUnknownOrNonUpdatableField(t *testing.T) {
	cases := map[string][]string{
		"empty mask":           nil,
		"unknown path":         {"no_such_field"},
		"status field":         {"ready_replicas"},
		"identity field":       {"application_id"},
		"wildcard with a path": {"*", "display_name"},
		"path under a scalar":  {"display_name.x"},
		"nested unknown path":  {"scaling.no_such"},
	}
	for name, paths := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := newService(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())

			// Act
			_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{DisplayName: "x"}, paths...))

			// Assert
			require.ErrorIs(t, err, application.ErrInvalidArgument)
		})
	}
}

func TestService_UpdateApplication_RefusesToChangeNameOrKind(t *testing.T) {
	cases := map[string]struct {
		resource *applicationv1.Application
		path     string
	}{
		"name": {&applicationv1.Application{Name: "other"}, "name"},
		"kind": {&applicationv1.Application{Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER}, "kind"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			app := existingApplication("app-aaaaaaaaaa", "web")
			app.Spec.Name = "web"
			c := newClient(t, readyEnvironment(testProject), app)

			// Act
			_, err := updateApplication(t, newService(c, newDirectory()), context.Background(), updateInput("app-aaaaaaaaaa", tc.resource, tc.path))

			// Assert
			require.ErrorIs(t, err, fieldmask.ErrImmutable)
			var stored paasv1beta1.Application
			require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "app-aaaaaaaaaa"}, &stored))
			require.Equal(t, "web", stored.Spec.Name)
			require.Equal(t, paasv1beta1.ApplicationKind(""), stored.Spec.Kind)
		})
	}
}

func TestService_UpdateApplication_IgnoresAnImmutableFieldSetToItsCurrentValue(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.Name = "web"
	s := newService(newClient(t, readyEnvironment(testProject), app), newDirectory())

	// Act: apply sends every field the manifest owns, name included.
	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Name: "web", DisplayName: "renamed"}, "name", "display_name"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "renamed", updated.Spec.DisplayName)
	require.Equal(t, "web", updated.Spec.Name)
}

func TestService_UpdateApplication_ChangesANestedPathAndKeepsItsSiblings(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 4, Metric: paasv1beta1.ScalingMetricCPU, TargetUtilization: 70}
	s := newService(newClient(t, readyEnvironment(testProject), app), newDirectory())

	// Act
	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{Scaling: &applicationv1.ScalingPolicy{MaxReplicas: 8}}, "scaling.max_replicas"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 8, Metric: paasv1beta1.ScalingMetricCPU, TargetUtilization: 70}, *updated.Spec.Scaling)
}

func TestService_UpdateApplication_ClearsAMaskedFieldThatIsUnset(t *testing.T) {
	// Arrange
	app := existingApplication("app-aaaaaaaaaa", "web")
	app.Spec.AutoBuild = &paasv1beta1.AutoBuildSpec{Enabled: true, URL: "https://git.example.com/a.git", Branch: "main"}
	s := newService(newClient(t, readyEnvironment(testProject), app), newDirectory())

	// Act
	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{}, "auto_build"))

	// Assert
	require.NoError(t, err)
	require.Nil(t, updated.Spec.AutoBuild)
}

func TestService_UpdateApplication_RejectsAnEmptyDisplayNameInTheMask(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())

	_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{}, "display_name"))

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

func TestService_UpdateApplication_EtagGuardsAgainstConcurrentChanges(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web"))
	s := newService(c, newDirectory())
	read, err := s.GetApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")
	require.NoError(t, err)
	readEtag := etag.FromResourceVersion(read.ResourceVersion)
	_, err = updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{DisplayName: "first"}, "display_name"))
	require.NoError(t, err)

	// Act: a second writer still holds the etag it read before the first update.
	_, errStale := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{DisplayName: "second", Etag: readEtag}, "display_name"))

	// Assert
	require.ErrorIs(t, errStale, etag.ErrMismatch)
	stored, errGet := s.GetApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")
	require.NoError(t, errGet)
	require.Equal(t, "first", stored.Spec.DisplayName)
}

func TestService_UpdateApplication_AcceptsTheCurrentEtag(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web")), newDirectory())
	read, err := s.GetApplication(context.Background(), testProject, testEnvID, "app-aaaaaaaaaa")
	require.NoError(t, err)

	// Act
	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa",
		&applicationv1.Application{DisplayName: "next", Etag: etag.FromResourceVersion(read.ResourceVersion)}, "display_name"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "next", updated.Spec.DisplayName)
}

// --- ListApplications name filter ---

func TestService_ListApplications_FiltersByName(t *testing.T) {
	// Arrange
	a := existingApplication("app-aaaaaaaaaa", "A")
	a.Spec.Name = "alpha"
	a.Labels[paasv1beta1.LabelName] = "alpha"
	b := existingApplication("app-bbbbbbbbbb", "B")
	b.Spec.Name = "beta"
	b.Labels[paasv1beta1.LabelName] = "beta"
	s := newService(newClient(t, readyEnvironment(testProject), a, b), newDirectory())

	// Act
	got, _, err := s.ListApplications(context.Background(), testProject, testEnvID, "beta", 0, "")
	none, _, errNone := s.ListApplications(context.Background(), testProject, testEnvID, "gamma", 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "app-bbbbbbbbbb", got[0].Name)
	require.NoError(t, errNone)
	require.Empty(t, none)
}

// --- CreateApplication idempotency (IMP-28) ---

func TestService_CreateApplication_ARetryWithTheSameRequestIDReturnsTheApplicationAlreadyCreated(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.RequestID = "req-1"
	first, err := s.CreateApplication(context.Background(), in)
	require.NoError(t, err)

	// Act
	second, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, first.Name, second.Name)
	var apps paasv1beta1.ApplicationList
	require.NoError(t, c.List(context.Background(), &apps))
	require.Len(t, apps.Items, 1)
}

func TestService_CreateApplication_ADifferentRequestIDForATakenNameIsStillRejected(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.RequestID = "req-1"
	_, err := s.CreateApplication(context.Background(), in)
	require.NoError(t, err)
	in.RequestID = "req-2"

	// Act
	_, err = s.CreateApplication(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, application.ErrNameTaken)
}

func TestService_CreateApplication_ARetryWithoutARequestIDIsStillRejected(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(c, newDirectory())
	in := createInput()
	in.RequestID = "req-1"
	_, err := s.CreateApplication(context.Background(), in)
	require.NoError(t, err)
	in.RequestID = ""

	// Act
	_, err = s.CreateApplication(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, application.ErrNameTaken)
}

func TestService_CreateApplication_InvalidRequestIDIsRejected(t *testing.T) {
	// Arrange
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())
	in := createInput()
	in.RequestID = strings.Repeat("x", 129)

	// Act
	_, err := s.CreateApplication(context.Background(), in)

	// Assert
	require.Error(t, err)
	require.NotErrorIs(t, err, application.ErrNameTaken)
}

// The API server refuses such a Deployment, so the Application would be stored and never run.
func TestService_RefusesResourcesThatKubernetesWouldReject(t *testing.T) {
	cpu := func(value string) corev1.ResourceList {
		return corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(value)}
	}
	for name, resources := range map[string]*paasv1beta1.ResourceSpec{
		"limit below request": {Requests: cpu("500m"), Limits: cpu("100m")},
		"negative request":    {Requests: cpu("-1")},
		"zero limit":          {Limits: cpu("0")},
	} {
		t.Run(name, func(t *testing.T) {
			s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())
			in := createInput()
			in.Resources = resources

			_, err := s.CreateApplication(context.Background(), in)

			require.ErrorIs(t, err, application.ErrInvalidArgument)
		})
	}
}

func TestService_UpdateApplication_RefusesResourcesThatKubernetesWouldReject(t *testing.T) {
	s := newService(newClient(t, readyEnvironment(testProject)), newDirectory())
	app, err := s.CreateApplication(context.Background(), createInput())
	require.NoError(t, err)
	resources := &applicationv1.ResourceRequirements{
		Requests: &applicationv1.ResourceQuantities{Cpu: "500m"}, Limits: &applicationv1.ResourceQuantities{Cpu: "100m"},
	}

	_, err = s.UpdateApplication(context.Background(), updateInput(app.Name, &applicationv1.Application{Etag: app.ResourceVersion, Resources: resources}, "resources"))

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}
