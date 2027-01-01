package release_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/requestid"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/release"
)

const (
	testProject = "proj-1"
	testEnvID   = "env-uuid-1"
	testNS      = "env-env-uuid-1"
	testAppID   = "app-aaaaaaaaaa"
	testBuildID = "bld-aaaaaaaaaa"
	testRelA    = "rel-aaaaaaaaaa"
	testRelB    = "rel-bbbbbbbbbb"
)

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Build{}, &paasv1beta1.Release{}).Build()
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

func application(name string) *paasv1beta1.Application {
	return &paasv1beta1.Application{
		Name: name, Namespace: testNS, UID: types.UID("uid-" + name),
		Spec: paasv1beta1.ApplicationSpec{DisplayName: "web"},
	}
}

func succeededBuild(name, applicationID string) *paasv1beta1.Build {
	return &paasv1beta1.Build{
		Name: name, Namespace: testNS,
		Spec:   paasv1beta1.BuildSpec{ApplicationRef: applicationID},
		Status: paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: "registry.example.com/p/web@sha256:abc"},
	}
}

func buildInPhase(name string, phase paasv1beta1.BuildPhase) *paasv1beta1.Build {
	b := succeededBuild(name, "")
	b.Status.Phase = phase
	return b
}

func existingRelease(name string, phase paasv1beta1.ReleasePhase) *paasv1beta1.Release {
	return &paasv1beta1.Release{
		Name: name, Namespace: testNS, Labels: map[string]string{
			paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID, paasv1beta1.LabelApplicationID: testAppID,
		},
		Spec: paasv1beta1.ReleaseSpec{
			ApplicationRef: testAppID, BuildRef: testBuildID,
			Container:       paasv1beta1.ContainerSpec{Port: 8080},
			RolloutStrategy: paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutRollingUpdate},
		},
		Status: paasv1beta1.ReleaseStatus{Phase: phase},
	}
}

func createInput() release.CreateInput {
	return release.CreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, ApplicationID: testAppID, BuildID: testBuildID,
		Container: paasv1beta1.ContainerSpec{Port: 8080},
	}
}

func baseObjects() []client.Object {
	return []client.Object{environment(testProject, true), application(testAppID), succeededBuild(testBuildID, testAppID)}
}

func TestService_CreateRelease_CreatesReleaseOwnedByApplicationWithDefaultStrategy(t *testing.T) {
	// Arrange
	c := newClient(t, baseObjects()...)
	svc := release.NewService(c)

	// Act
	got, err := svc.CreateRelease(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	require.True(t, workloadid.Valid(workloadid.Release, got.Name))
	require.Equal(t, testNS, got.Namespace)
	require.Equal(t, testAppID, got.Spec.ApplicationRef)
	require.Equal(t, testBuildID, got.Spec.BuildRef)
	require.Equal(t, paasv1beta1.RolloutRollingUpdate, got.Spec.RolloutStrategy.Type)
	require.Equal(t, testProject, got.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, got.Labels[paasv1beta1.LabelEnvironmentID])
	require.Equal(t, testAppID, got.Labels[paasv1beta1.LabelApplicationID])
	require.Len(t, got.OwnerReferences, 1)
	require.Equal(t, "Application", got.OwnerReferences[0].Kind)
	require.Equal(t, types.UID("uid-"+testAppID), got.OwnerReferences[0].UID)
	var stored paasv1beta1.Release
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: got.Name}, &stored))
	require.Equal(t, int32(8080), stored.Spec.Container.Port)
}

func TestService_CreateRelease_AcceptsStandaloneBuild(t *testing.T) {
	objs := []client.Object{environment(testProject, true), application(testAppID), succeededBuild(testBuildID, "")}
	svc := release.NewService(newClient(t, objs...))

	_, err := svc.CreateRelease(context.Background(), createInput())

	require.NoError(t, err)
}

func TestService_CreateRelease_KeepsCanaryStrategy(t *testing.T) {
	svc := release.NewService(newClient(t, baseObjects()...))
	in := createInput()
	in.RolloutStrategy = paasv1beta1.RolloutStrategy{
		Type:        paasv1beta1.RolloutCanary,
		CanarySteps: []paasv1beta1.CanaryStep{{Weight: 10}, {Weight: 50}},
		Analysis:    &paasv1beta1.RolloutAnalysis{Enabled: true, Profile: "default"},
	}

	got, err := svc.CreateRelease(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.RolloutCanary, got.Spec.RolloutStrategy.Type)
	require.Len(t, got.Spec.RolloutStrategy.CanarySteps, 2)
	require.True(t, got.Spec.RolloutStrategy.Analysis.Enabled)
}

func TestService_CreateRelease_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*release.CreateInput)
	}{
		{"empty project", func(in *release.CreateInput) { in.ProjectID = "" }},
		{"malformed environment", func(in *release.CreateInput) { in.EnvironmentID = "Bad/Env" }},
		{"malformed application id", func(in *release.CreateInput) { in.ApplicationID = "nope" }},
		{"malformed build id", func(in *release.CreateInput) { in.BuildID = "nope" }},
		{"malformed config ref", func(in *release.CreateInput) { in.ConfigRef = "Bad_Name" }},
		{"port zero", func(in *release.CreateInput) { in.Container.Port = 0 }},
		{"port too large", func(in *release.CreateInput) { in.Container.Port = 65536 }},
		{"env name invalid", func(in *release.CreateInput) {
			in.Container.Env = []paasv1beta1.EnvVar{{Name: "1BAD", Value: "x"}}
		}},
		{"env name reserved", func(in *release.CreateInput) {
			in.Container.Env = []paasv1beta1.EnvVar{{Name: "MINERVA_API_URL", Value: "http://evil"}}
		}},
		{"env name duplicated", func(in *release.CreateInput) {
			in.Container.Env = []paasv1beta1.EnvVar{{Name: "A", Value: "1"}, {Name: "A", Value: "2"}}
		}},
		{"http probe without path", func(in *release.CreateInput) {
			in.Container.ReadinessProbe = &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeHTTP}
		}},
		{"exec probe without command", func(in *release.CreateInput) {
			in.Container.LivenessProbe = &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeExec}
		}},
		{"unknown probe type", func(in *release.CreateInput) {
			in.Container.ReadinessProbe = &paasv1beta1.ProbeSpec{Type: "grpc"}
		}},
		{"unknown rollout type", func(in *release.CreateInput) { in.RolloutStrategy.Type = "BlueGreen" }},
		{"canary without steps", func(in *release.CreateInput) { in.RolloutStrategy.Type = paasv1beta1.RolloutCanary }},
		{"steps on rolling update", func(in *release.CreateInput) {
			in.RolloutStrategy.Type = paasv1beta1.RolloutRollingUpdate
			in.RolloutStrategy.CanarySteps = []paasv1beta1.CanaryStep{{Weight: 10}}
		}},
		{"canary weight over 100", func(in *release.CreateInput) {
			in.RolloutStrategy = paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 101}}}
		}},
		{"canary weights not ascending", func(in *release.CreateInput) {
			in.RolloutStrategy = paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 50}, {Weight: 20}}}
		}},
		{"analysis on rolling update", func(in *release.CreateInput) {
			in.RolloutStrategy = paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutRollingUpdate, Analysis: &paasv1beta1.RolloutAnalysis{Enabled: true}}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := release.NewService(newClient(t, baseObjects()...))
			in := createInput()
			tc.mutate(&in)

			_, err := svc.CreateRelease(context.Background(), in)

			require.ErrorIs(t, err, release.ErrInvalidArgument)
		})
	}
}

func TestService_CreateRelease_ErrorsWhenPrerequisitesAreMissing(t *testing.T) {
	tests := []struct {
		name string
		objs []client.Object
		want error
	}{
		{"no environment", nil, release.ErrEnvironmentNotFound},
		{"foreign environment", []client.Object{environment("other", true), application(testAppID), succeededBuild(testBuildID, testAppID)}, release.ErrEnvironmentNotFound},
		{"no application", []client.Object{environment(testProject, true), succeededBuild(testBuildID, "")}, release.ErrApplicationNotFound},
		{"no build", []client.Object{environment(testProject, true), application(testAppID)}, release.ErrBuildNotFound},
		{"build of another application", []client.Object{environment(testProject, true), application(testAppID), succeededBuild(testBuildID, "app-bbbbbbbbbb")}, release.ErrInvalidArgument},
		{"build running", []client.Object{environment(testProject, true), application(testAppID), buildInPhase(testBuildID, paasv1beta1.BuildPhaseRunning)}, release.ErrBuildNotSucceeded},
		{"build failed", []client.Object{environment(testProject, true), application(testAppID), buildInPhase(testBuildID, paasv1beta1.BuildPhaseFailed)}, release.ErrBuildNotSucceeded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := release.NewService(newClient(t, tc.objs...))

			_, err := svc.CreateRelease(context.Background(), createInput())

			require.ErrorIs(t, err, tc.want)
		})
	}
}

// buildDeletedOnReleaseCreate returns a client that deletes the Build right
// after a Release is written, the way build-controller's TTL GC can when it
// checked for references just before the Release existed.
func buildDeletedOnReleaseCreate(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Build{}, &paasv1beta1.Release{}).
		WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if err := c.Create(ctx, obj, opts...); err != nil {
				return err
			}
			if _, ok := obj.(*paasv1beta1.Release); ok {
				return c.Delete(ctx, &paasv1beta1.Build{Name: testBuildID, Namespace: testNS})
			}
			return nil
		}}).Build()
}

func TestService_CreateRelease_FailsReleaseWhenBuildIsDeletedAfterCreation(t *testing.T) {
	// Arrange
	c := buildDeletedOnReleaseCreate(t, baseObjects()...)
	svc := release.NewService(c)

	// Act
	_, err := svc.CreateRelease(context.Background(), createInput())

	// Assert
	require.ErrorIs(t, err, release.ErrBuildNotFound)
	var list paasv1beta1.ReleaseList
	require.NoError(t, c.List(context.Background(), &list))
	require.Len(t, list.Items, 1)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, list.Items[0].Status.Phase)
	cond := apimeta.FindStatusCondition(list.Items[0].Status.Conditions, paasv1beta1.ConditionReleaseReady)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "BuildNotFound", cond.Reason)
}

func TestService_CreateRelease_FailedReleaseCannotBePromoted(t *testing.T) {
	// Arrange
	c := buildDeletedOnReleaseCreate(t, baseObjects()...)
	svc := release.NewService(c)
	_, err := svc.CreateRelease(context.Background(), createInput())
	require.ErrorIs(t, err, release.ErrBuildNotFound)
	var list paasv1beta1.ReleaseList
	require.NoError(t, c.List(context.Background(), &list))

	// Act
	_, err = svc.PromoteRelease(context.Background(), testProject, testEnvID, list.Items[0].Name)

	// Assert
	require.ErrorIs(t, err, release.ErrReleaseNotPromotable)
}

func TestService_CreateRelease_NamespaceNotReadyIsRetryable(t *testing.T) {
	svc := release.NewService(newClient(t, environment(testProject, false)))

	_, err := svc.CreateRelease(context.Background(), createInput())

	var notReady *release.NamespaceNotReadyError
	require.True(t, errors.As(err, &notReady))
}

func TestService_GetRelease(t *testing.T) {
	c := newClient(t, environment(testProject, true), existingRelease(testRelA, ""))
	svc := release.NewService(c)

	got, err := svc.GetRelease(context.Background(), testProject, testEnvID, testRelA)
	require.NoError(t, err)
	require.Equal(t, testRelA, got.Name)

	_, err = svc.GetRelease(context.Background(), testProject, testEnvID, testRelB)
	require.ErrorIs(t, err, release.ErrReleaseNotFound)

	_, err = svc.GetRelease(context.Background(), "other", testEnvID, testRelA)
	require.ErrorIs(t, err, release.ErrReleaseNotFound, "a foreign project must look like a missing release")

	_, err = svc.GetRelease(context.Background(), testProject, testEnvID, "bad")
	require.ErrorIs(t, err, release.ErrInvalidArgument)
}

func TestService_ListReleases_PagesByNameAndFiltersByApplication(t *testing.T) {
	other := existingRelease("rel-cccccccccc", "")
	other.Labels[paasv1beta1.LabelApplicationID] = "app-bbbbbbbbbb"
	other.Spec.ApplicationRef = "app-bbbbbbbbbb"
	c := newClient(t, environment(testProject, true), existingRelease(testRelB, ""), existingRelease(testRelA, ""), other)
	svc := release.NewService(c)

	page1, next, err := svc.ListReleases(context.Background(), testProject, testEnvID, testAppID, 1, "")
	require.NoError(t, err)
	require.Len(t, page1, 1)
	require.Equal(t, testRelA, page1[0].Name)
	require.NotEmpty(t, next)

	page2, next, err := svc.ListReleases(context.Background(), testProject, testEnvID, testAppID, 1, next)
	require.NoError(t, err)
	require.Len(t, page2, 1)
	require.Equal(t, testRelB, page2[0].Name)
	require.Empty(t, next)
}

func TestService_ListReleases_EmptyWhenEnvironmentDoesNotExistYet(t *testing.T) {
	svc := release.NewService(newClient(t))

	got, next, err := svc.ListReleases(context.Background(), testProject, testEnvID, testAppID, 0, "")

	require.NoError(t, err)
	require.Empty(t, got)
	require.Empty(t, next)
}

func TestService_ListReleases_RejectsBadInput(t *testing.T) {
	svc := release.NewService(newClient(t, environment(testProject, true)))

	_, _, err := svc.ListReleases(context.Background(), testProject, testEnvID, "", 0, "")
	require.ErrorIs(t, err, release.ErrInvalidArgument, "application_id is required")

	_, _, err = svc.ListReleases(context.Background(), testProject, testEnvID, testAppID, 0, "!!!")
	require.ErrorIs(t, err, release.ErrInvalidArgument)
}

func activeReleaseRef(t *testing.T, c client.Client) string {
	t.Helper()
	var app paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testAppID}, &app))
	return app.Spec.ActiveReleaseRef
}

func TestService_PromoteRelease_SetsActiveReleaseRef(t *testing.T) {
	c := newClient(t, environment(testProject, true), application(testAppID), existingRelease(testRelA, paasv1beta1.ReleasePhasePending))
	svc := release.NewService(c)

	got, err := svc.PromoteRelease(context.Background(), testProject, testEnvID, testRelA)

	require.NoError(t, err)
	require.Equal(t, testRelA, got.Name)
	require.Equal(t, testRelA, activeReleaseRef(t, c))
}

func TestService_PromoteRelease_AcceptsReleaseTheOrchestratorHasNotTouchedYet(t *testing.T) {
	c := newClient(t, environment(testProject, true), application(testAppID), existingRelease(testRelA, ""))

	_, err := release.NewService(c).PromoteRelease(context.Background(), testProject, testEnvID, testRelA)

	require.NoError(t, err)
	require.Equal(t, testRelA, activeReleaseRef(t, c))
}

func TestService_PromoteRelease_IsIdempotentForTheCurrentlyActiveRelease(t *testing.T) {
	app := application(testAppID)
	app.Spec.ActiveReleaseRef = testRelA
	c := newClient(t, environment(testProject, true), app, existingRelease(testRelA, paasv1beta1.ReleasePhaseRollingOut))

	_, err := release.NewService(c).PromoteRelease(context.Background(), testProject, testEnvID, testRelA)

	require.NoError(t, err)
	require.Equal(t, testRelA, activeReleaseRef(t, c))
}

func TestService_PromoteRelease_RejectsReleasesThatAreNotPromotable(t *testing.T) {
	for _, phase := range []paasv1beta1.ReleasePhase{paasv1beta1.ReleasePhaseSuperseded, paasv1beta1.ReleasePhaseFailed, paasv1beta1.ReleasePhaseActive} {
		t.Run(string(phase), func(t *testing.T) {
			c := newClient(t, environment(testProject, true), application(testAppID), existingRelease(testRelA, phase))

			_, err := release.NewService(c).PromoteRelease(context.Background(), testProject, testEnvID, testRelA)

			require.ErrorIs(t, err, release.ErrReleaseNotPromotable)
			require.Empty(t, activeReleaseRef(t, c), "a rejected promote must not touch the Application")
		})
	}
}

func TestService_PromoteRelease_NotFoundCases(t *testing.T) {
	svc := release.NewService(newClient(t, environment(testProject, true), existingRelease(testRelA, "")))

	_, err := svc.PromoteRelease(context.Background(), testProject, testEnvID, testRelB)
	require.ErrorIs(t, err, release.ErrReleaseNotFound)

	_, err = svc.PromoteRelease(context.Background(), testProject, testEnvID, testRelA)
	require.ErrorIs(t, err, release.ErrApplicationNotFound, "release exists but its application does not")
}

func TestService_RollbackRelease_SetsActiveReleaseRefToSupersededRelease(t *testing.T) {
	app := application(testAppID)
	app.Spec.ActiveReleaseRef = testRelB
	c := newClient(t, environment(testProject, true), app,
		existingRelease(testRelA, paasv1beta1.ReleasePhaseSuperseded), existingRelease(testRelB, paasv1beta1.ReleasePhaseActive))

	got, err := release.NewService(c).RollbackRelease(context.Background(), testProject, testEnvID, testRelA)

	require.NoError(t, err)
	require.Equal(t, testRelA, got.Name)
	require.Equal(t, testRelA, activeReleaseRef(t, c))
}

// A canary that failed or stalled leaves the Release it replaced Active while
// the Application already points at the failed one.
func TestService_RollbackRelease_ReturnsToTheReleaseStillServing(t *testing.T) {
	app := application(testAppID)
	app.Spec.ActiveReleaseRef = testRelB
	c := newClient(t, environment(testProject, true), app,
		existingRelease(testRelA, paasv1beta1.ReleasePhaseActive), existingRelease(testRelB, paasv1beta1.ReleasePhaseFailed))

	_, err := release.NewService(c).RollbackRelease(context.Background(), testProject, testEnvID, testRelA)

	require.NoError(t, err)
	require.Equal(t, testRelA, activeReleaseRef(t, c))
}

func TestService_RollbackRelease_IsIdempotentForTheCurrentlyActiveRelease(t *testing.T) {
	app := application(testAppID)
	app.Spec.ActiveReleaseRef = testRelA
	c := newClient(t, environment(testProject, true), app, existingRelease(testRelA, paasv1beta1.ReleasePhaseActive))

	_, err := release.NewService(c).RollbackRelease(context.Background(), testProject, testEnvID, testRelA)

	require.NoError(t, err)
	require.Equal(t, testRelA, activeReleaseRef(t, c))
}

func TestService_RollbackRelease_RejectsReleasesThatWereNeverActive(t *testing.T) {
	for _, phase := range []paasv1beta1.ReleasePhase{"", paasv1beta1.ReleasePhasePending, paasv1beta1.ReleasePhaseFailed} {
		t.Run(string(phase), func(t *testing.T) {
			c := newClient(t, environment(testProject, true), application(testAppID), existingRelease(testRelA, phase))

			_, err := release.NewService(c).RollbackRelease(context.Background(), testProject, testEnvID, testRelA)

			require.ErrorIs(t, err, release.ErrReleaseNotRollbackable)
		})
	}
}

func TestService_RollbackRelease_IsRefusedWhileAnotherRolloutIsInProgress(t *testing.T) {
	app := application(testAppID)
	app.Spec.ActiveReleaseRef = testRelB
	c := newClient(t, environment(testProject, true), app,
		existingRelease(testRelA, paasv1beta1.ReleasePhaseSuperseded), existingRelease(testRelB, paasv1beta1.ReleasePhaseRollingOut))

	_, err := release.NewService(c).RollbackRelease(context.Background(), testProject, testEnvID, testRelA)

	require.ErrorIs(t, err, release.ErrRolloutInProgress)
	require.Equal(t, testRelB, activeReleaseRef(t, c), "a refused rollback must not touch the Application")
	require.ErrorContains(t, err, "create a new Release from the previous Build and promote it")
}

func workerApplication(name string) *paasv1beta1.Application {
	app := application(name)
	app.Spec.Kind = paasv1beta1.ApplicationKindWorker
	return app
}

func workerObjects() []client.Object {
	return []client.Object{environment(testProject, true), workerApplication(testAppID), succeededBuild(testBuildID, testAppID)}
}

func TestService_CreateRelease_acceptsWorkerReleaseWithoutPort(t *testing.T) {
	// Arrange
	svc := release.NewService(newClient(t, workerObjects()...))
	in := createInput()
	in.Container = paasv1beta1.ContainerSpec{Command: []string{"consume"}}

	// Act
	got, err := svc.CreateRelease(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Zero(t, got.Spec.Container.Port)
	require.Equal(t, paasv1beta1.RolloutRollingUpdate, got.Spec.RolloutStrategy.Type)
}

func TestService_CreateRelease_acceptsPortOnWorker(t *testing.T) {
	// Arrange (ADR-0177: a worker may declare one internal TCP port)
	svc := release.NewService(newClient(t, workerObjects()...))

	// Act
	got, err := svc.CreateRelease(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	require.Equal(t, createInput().Container.Port, got.Spec.Container.Port)
}

func TestService_CreateRelease_rejectsOutOfRangePortOnWorker(t *testing.T) {
	svc := release.NewService(newClient(t, workerObjects()...))
	in := createInput()
	in.Container.Port = 70000

	_, err := svc.CreateRelease(context.Background(), in)

	require.ErrorIs(t, err, release.ErrInvalidArgument)
	require.ErrorContains(t, err, "container.port")
}

func TestService_CreateRelease_rejectsCanaryOnWorker(t *testing.T) {
	svc := release.NewService(newClient(t, workerObjects()...))
	in := createInput()
	in.Container.Port = 0
	in.RolloutStrategy = paasv1beta1.RolloutStrategy{
		Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 50}},
	}

	_, err := svc.CreateRelease(context.Background(), in)

	require.ErrorIs(t, err, release.ErrInvalidArgument)
	require.ErrorContains(t, err, "worker")
}

func TestService_CreateRelease_requiresPortOnWeb(t *testing.T) {
	svc := release.NewService(newClient(t, baseObjects()...))
	in := createInput()
	in.Container.Port = 0

	_, err := svc.CreateRelease(context.Background(), in)

	require.ErrorIs(t, err, release.ErrInvalidArgument)
	require.ErrorContains(t, err, "container.port")
}

func TestService_CreateRelease_workerWithoutPortAcceptsOnlyExecProbes(t *testing.T) {
	cases := map[string]paasv1beta1.ProbeSpec{
		"http": {Type: paasv1beta1.ProbeHTTP, Path: "/healthz"},
		"tcp":  {Type: paasv1beta1.ProbeTCP},
	}
	for name, probe := range cases {
		t.Run(name, func(t *testing.T) {
			svc := release.NewService(newClient(t, workerObjects()...))
			in := createInput()
			in.Container = paasv1beta1.ContainerSpec{LivenessProbe: &probe}

			_, err := svc.CreateRelease(context.Background(), in)

			require.ErrorIs(t, err, release.ErrInvalidArgument)
			require.ErrorContains(t, err, "exec")
		})
	}
}

func TestService_CreateRelease_workerWithPortAcceptsTCPButNotHTTPProbes(t *testing.T) {
	// Arrange
	svc := release.NewService(newClient(t, workerObjects()...))
	tcp := paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeTCP}
	in := createInput()
	in.Container.ReadinessProbe, in.Container.LivenessProbe = &tcp, &tcp

	// Act
	_, err := svc.CreateRelease(context.Background(), in)

	// Assert
	require.NoError(t, err)

	// Act: an http probe is refused, because a worker need not speak HTTP
	http := paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeHTTP, Path: "/healthz"}
	bad := createInput()
	bad.Container.ReadinessProbe = &http
	_, err = svc.CreateRelease(context.Background(), bad)

	// Assert
	require.ErrorIs(t, err, release.ErrInvalidArgument)
	require.ErrorContains(t, err, "http")
}

func TestService_CreateRelease_workerAcceptsExecProbes(t *testing.T) {
	svc := release.NewService(newClient(t, workerObjects()...))
	in := createInput()
	probe := paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeExec, Command: []string{"true"}}
	in.Container = paasv1beta1.ContainerSpec{ReadinessProbe: &probe, LivenessProbe: &probe}

	_, err := svc.CreateRelease(context.Background(), in)

	require.NoError(t, err)
}

func volumeApplication(name string) *paasv1beta1.Application {
	app := application(name)
	app.Spec.Volumes = []paasv1beta1.VolumeMount{{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/data"}}
	return app
}

func TestService_CreateRelease_refusesACanaryForAnApplicationWithAVolume(t *testing.T) {
	// Arrange
	objs := []client.Object{environment(testProject, true), volumeApplication(testAppID), succeededBuild(testBuildID, testAppID)}
	svc := release.NewService(newClient(t, objs...))
	in := createInput()
	in.RolloutStrategy = paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 50}}}

	// Act
	_, err := svc.CreateRelease(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, release.ErrInvalidArgument)
	require.ErrorContains(t, err, "volume")
}

func TestService_CreateRelease_acceptsARollingUpdateForAnApplicationWithAVolume(t *testing.T) {
	// Arrange
	objs := []client.Object{environment(testProject, true), volumeApplication(testAppID), succeededBuild(testBuildID, testAppID)}
	svc := release.NewService(newClient(t, objs...))

	// Act
	_, err := svc.CreateRelease(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
}

func TestService_CreateRelease_ARetryWithTheSameRequestIDReturnsTheFirstRelease(t *testing.T) {
	c := newClient(t, baseObjects()...)
	svc := release.NewService(c)
	in := createInput()
	in.RequestID = "retry-1"

	first, err := svc.CreateRelease(context.Background(), in)
	require.NoError(t, err)
	again, err := svc.CreateRelease(context.Background(), in)
	require.NoError(t, err)
	in.RequestID = "retry-2"
	other, err := svc.CreateRelease(context.Background(), in)
	require.NoError(t, err)

	require.True(t, workloadid.Valid(workloadid.Release, first.Name))
	require.Equal(t, first.Name, again.Name)
	require.NotEqual(t, first.Name, other.Name)

	in.RequestID = strings.Repeat("x", requestid.MaxLength+1)
	_, err = svc.CreateRelease(context.Background(), in)
	require.Error(t, err)
}
