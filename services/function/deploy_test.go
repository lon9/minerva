package function_test

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/workloadid"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/function"
)

type fakeBuildTrigger struct {
	got   build.TriggerInput
	calls int
	err   error
}

func (f *fakeBuildTrigger) TriggerBuild(_ context.Context, in build.TriggerInput) (*paasv1beta1.Build, error) {
	f.calls++
	f.got = in
	if f.err != nil {
		return nil, f.err
	}
	return &paasv1beta1.Build{Name: testBuild, Namespace: testNS}, nil
}

func gitSource() *buildv1.BuildSource {
	return &buildv1.BuildSource{Source: &buildv1.BuildSource_Git{Git: &buildv1.GitSource{Url: "https://git.test/r.git", Ref: "main"}}}
}

func deployInput() function.DeployInput {
	return function.DeployInput{
		ProjectID: testProject, EnvironmentID: testEnvID, FunctionID: testFunction,
		Source: gitSource(), EntryPoint: "handler", Runtime: "nodejs", ConfigRef: "cfg-1",
	}
}

// --- DeployFunction ---

func TestService_DeployFunction_StartsAStandaloneBuildWithTheFrameworkTarget(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{}

	// Act
	res, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), deployInput())

	// Assert
	require.NoError(t, err)
	require.Equal(t, testBuild, res.BuildID)
	require.Empty(t, res.VersionID)
	require.Equal(t, 1, trigger.calls)
	require.Equal(t, testProject, trigger.got.ProjectID)
	require.Equal(t, testEnvID, trigger.got.EnvironmentID)
	require.Empty(t, trigger.got.ApplicationID)
	require.Equal(t, testFunction, trigger.got.DestinationRepository)
	require.Equal(t, paasv1beta1.BuilderBuildpacks, trigger.got.Builder)
	require.Equal(t, paasv1beta1.BuildpacksProfileFunction, trigger.got.BuildpacksProfile)
	require.Equal(t, paasv1beta1.BuildSourceGit, trigger.got.Source.Type)
	require.ElementsMatch(t, []paasv1beta1.BuildEnvVar{
		{Name: "GOOGLE_FUNCTION_TARGET", Value: "handler"},
		{Name: "GOOGLE_FUNCTION_SIGNATURE_TYPE", Value: "http"},
		{Name: "GOOGLE_RUNTIME", Value: "nodejs"},
	}, trigger.got.BuildEnv)
}

func TestService_DeployFunction_RecordsTheDeployIntentOnTheBuild(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{}
	in := deployInput()
	in.Container = paasv1beta1.FunctionContainerSpec{Args: []string{"--x"}}

	// Act
	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), in)

	// Assert
	require.NoError(t, err)
	intent, ok, err := function.ParseDeployIntent(trigger.got.Annotations)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, function.DeployIntent{
		FunctionID: testFunction, EntryPoint: "handler", ConfigRef: "cfg-1",
		Container: paasv1beta1.FunctionContainerSpec{Args: []string{"--x"}},
	}, intent)
}

func TestService_DeployFunction_ExistingImageNeedsNoBuilderOrRuntime(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{}
	in := function.DeployInput{
		ProjectID: testProject, EnvironmentID: testEnvID, FunctionID: testFunction,
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: "registry.test/p/app@sha256:abc"}},
	}

	// Act
	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Empty(t, trigger.got.Builder)
	require.Empty(t, trigger.got.BuildEnv)
}

func TestService_DeployFunction_RejectsBadInputBeforeStartingABuild(t *testing.T) {
	cases := map[string]func(*function.DeployInput){
		"no source":                 func(in *function.DeployInput) { in.Source = nil },
		"unknown runtime":           func(in *function.DeployInput) { in.Runtime = "cobol" },
		"missing runtime":           func(in *function.DeployInput) { in.Runtime = "" },
		"missing entry point":       func(in *function.DeployInput) { in.EntryPoint = "" },
		"malformed entry point":     func(in *function.DeployInput) { in.EntryPoint = "a b;c" },
		"malformed config ref":      func(in *function.DeployInput) { in.ConfigRef = "Not_A_Label" },
		"function id of wrong kind": func(in *function.DeployInput) { in.FunctionID = "app-aaaaaaaaaa" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), functionWithUID())
			trigger := &fakeBuildTrigger{}
			in := deployInput()
			mutate(&in)

			// Act
			_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, function.ErrInvalidArgument)
			require.Zero(t, trigger.calls)
		})
	}
}

func TestService_DeployFunction_UnknownFunctionIsNotFound(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	trigger := &fakeBuildTrigger{}

	// Act
	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), deployInput())

	// Assert
	require.ErrorIs(t, err, function.ErrFunctionNotFound)
	require.Zero(t, trigger.calls)
}

func TestService_DeployFunction_MapsBuildValidationFailuresToInvalidArgument(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{err: errors.Join(build.ErrInvalidArgument, errors.New("registry not allowed"))}

	// Act
	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), deployInput())

	// Assert
	require.ErrorIs(t, err, function.ErrInvalidArgument)
}

func TestService_DeployFunction_MapsAMissingGitCredentialToInvalidArgument(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{err: build.ErrGitCredentialNotFound}

	// Act
	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), deployInput())

	// Assert
	require.ErrorIs(t, err, function.ErrInvalidArgument)
	require.ErrorIs(t, err, build.ErrGitCredentialNotFound)
}

func TestService_DeployFunction_WithoutABuildTriggerStaysUnimplemented(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())

	// Act
	_, err := newService(c).DeployFunction(context.Background(), deployInput())

	// Assert
	require.ErrorIs(t, err, function.ErrNotImplemented)
}

// --- Deployer (Build succeeded -> FunctionVersion -> Activate) ---

func deployBuild(t *testing.T, phase paasv1beta1.BuildPhase, created int64) *paasv1beta1.Build {
	t.Helper()
	b := succeededBuild(testBuild)
	b.CreationTimestamp = metav1.Unix(created, 0)
	b.Status.Phase = phase
	annotations := map[string]string{}
	trigger := &fakeBuildTrigger{}
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), deployInput())
	require.NoError(t, err)
	maps.Copy(annotations, trigger.got.Annotations)
	b.Annotations = annotations
	return b
}

func reconcileDeploy(t *testing.T, c client.Client) error {
	t.Helper()
	return function.NewDeployer(c).DeployFromBuild(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuild})
}

func listVersions(t *testing.T, c client.Client) []paasv1beta1.FunctionVersion {
	t.Helper()
	var list paasv1beta1.FunctionVersionList
	require.NoError(t, c.List(context.Background(), &list, client.InNamespace(testNS)))
	return list.Items
}

func TestDeployer_SucceededBuildBecomesAnActiveVersion(t *testing.T) {
	// Arrange
	b := deployBuild(t, paasv1beta1.BuildPhaseSucceeded, 100)
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), b)

	// Act
	err := reconcileDeploy(t, c)

	// Assert
	require.NoError(t, err)
	versions := listVersions(t, c)
	require.Len(t, versions, 1)
	v := versions[0]
	require.True(t, workloadid.Valid(workloadid.FunctionVersion, v.Name), "name %q", v.Name)
	require.Equal(t, paasv1beta1.FunctionVersionSpec{FunctionRef: testFunction, BuildRef: testBuild, EntryPoint: "handler", ConfigRef: "cfg-1"}, v.Spec)
	require.Equal(t, testFunction, v.Labels[paasv1beta1.LabelFunctionID])
	require.Equal(t, "Function", v.OwnerReferences[0].Kind)
	var fn paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &fn))
	require.Equal(t, v.Name, fn.Spec.ActiveVersionRef)
	var stored paasv1beta1.Build
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuild}, &stored))
	require.Equal(t, v.Name, stored.Annotations[paasv1beta1.AnnotationBuildFunctionDeployed])
}

func TestDeployer_IsIdempotentAcrossReruns(t *testing.T) {
	// Arrange
	b := deployBuild(t, paasv1beta1.BuildPhaseSucceeded, 100)
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), b)
	require.NoError(t, reconcileDeploy(t, c))

	// Act
	err := reconcileDeploy(t, c)

	// Assert
	require.NoError(t, err)
	require.Len(t, listVersions(t, c), 1)
}

func TestDeployer_ResumesAfterAnInterruptedAttemptWithoutASecondVersion(t *testing.T) {
	// Arrange: the version exists but the Build was never marked deployed.
	b := deployBuild(t, paasv1beta1.BuildPhaseSucceeded, 100)
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), b)
	require.NoError(t, reconcileDeploy(t, c))
	var stored paasv1beta1.Build
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuild}, &stored))
	delete(stored.Annotations, paasv1beta1.AnnotationBuildFunctionDeployed)
	require.NoError(t, c.Update(context.Background(), &stored))

	// Act
	err := reconcileDeploy(t, c)

	// Assert
	require.NoError(t, err)
	require.Len(t, listVersions(t, c), 1)
}

func TestDeployer_IgnoresBuildsThatAreNotFinishedOrNotFunctionDeploys(t *testing.T) {
	cases := map[string]*paasv1beta1.Build{
		"running":            deployBuild(t, paasv1beta1.BuildPhaseRunning, 100),
		"not a deploy build": succeededBuild(testBuild),
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), functionWithUID(), b)

			// Act
			err := reconcileDeploy(t, c)

			// Assert
			require.NoError(t, err)
			require.Empty(t, listVersions(t, c))
		})
	}
}

func TestDeployer_DeletedFunctionOrBuildIsNothingToDo(t *testing.T) {
	// Arrange: the Function is gone.
	b := deployBuild(t, paasv1beta1.BuildPhaseSucceeded, 100)
	c := newClient(t, readyEnvironment(testProject), b)

	// Act / Assert
	require.NoError(t, reconcileDeploy(t, c))
	require.Empty(t, listVersions(t, c))
	// The Build is gone too.
	require.NoError(t, function.NewDeployer(newClient(t)).DeployFromBuild(context.Background(), types.NamespacedName{Namespace: testNS, Name: "bld-zzzzzzzzzz"}))
}

func TestDeployer_LateBuildDoesNotRollBackToOlderCode(t *testing.T) {
	// Arrange: the active version came from a Build created after this one.
	newer := succeededBuild("bld-newer00000")
	newer.CreationTimestamp = metav1.Unix(200, 0)
	active := existingVersion("fnv-aaaaaaaaaa", testFunction, metav1.Unix(210, 0).Time)
	active.Spec.BuildRef = newer.Name
	fn := functionWithUID()
	fn.Spec.ActiveVersionRef = active.Name
	b := deployBuild(t, paasv1beta1.BuildPhaseSucceeded, 100)
	c := newClient(t, readyEnvironment(testProject), fn, newer, active, b)

	// Act
	err := reconcileDeploy(t, c)

	// Assert
	require.NoError(t, err)
	var got paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &got))
	require.Equal(t, active.Name, got.Spec.ActiveVersionRef)
	require.Len(t, listVersions(t, c), 2, "the late build still gets its own, inactive, version")
}

type recordedEvents struct{ events []platformevents.Event }

func (r *recordedEvents) Record(_ context.Context, e platformevents.Event) {
	r.events = append(r.events, e)
}

func failedDeployBuild(t *testing.T) *paasv1beta1.Build {
	t.Helper()
	b := deployBuild(t, paasv1beta1.BuildPhaseFailed, 100)
	b.Status.Conditions = []metav1.Condition{{Type: paasv1beta1.ConditionBuildSucceeded, Status: metav1.ConditionFalse, Reason: "BuildFailed", Message: "buildpack exited 51"}}
	return b
}

func TestDeployer_FailedBuildRecordsFunctionFailedOnceAndCreatesNoVersion(t *testing.T) {
	// Arrange
	rec := &recordedEvents{}
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), failedDeployBuild(t))
	d := function.NewDeployer(c, function.WithDeployNotifier(rec))
	key := types.NamespacedName{Namespace: testNS, Name: testBuild}

	// Act
	require.NoError(t, d.DeployFromBuild(context.Background(), key))
	require.NoError(t, d.DeployFromBuild(context.Background(), key))

	// Assert
	require.Empty(t, listVersions(t, c))
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "function.failed", e.EventType)
	require.Equal(t, platformevents.SeverityError, e.Severity)
	require.Equal(t, platformevents.ScopeProject, e.Scope)
	require.Equal(t, testProject, e.ProjectID)
	require.JSONEq(t, `{"function_id":"`+testFunction+`","build_id":"`+testBuild+`","reason":"BuildFailed","message":"buildpack exited 51"}`, e.Payload)
}

func TestDeployer_CancelledBuildRecordsFunctionFailedAndCreatesNoVersion(t *testing.T) {
	// Arrange
	rec := &recordedEvents{}
	b := deployBuild(t, paasv1beta1.BuildPhaseCancelled, 100)
	b.Status.Conditions = []metav1.Condition{{Type: paasv1beta1.ConditionBuildSucceeded, Status: metav1.ConditionFalse, Reason: "Cancelled", Message: "the build was cancelled"}}
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), b)
	d := function.NewDeployer(c, function.WithDeployNotifier(rec))

	// Act
	require.NoError(t, d.DeployFromBuild(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuild}))

	// Assert
	require.Empty(t, listVersions(t, c))
	require.Len(t, rec.events, 1)
	require.Contains(t, rec.events[0].Payload, `"reason":"Cancelled"`)
}

func TestDeployer_FailedBuildWithoutANotifierIsStillMarked(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), failedDeployBuild(t))

	// Act
	err := reconcileDeploy(t, c)

	// Assert
	require.NoError(t, err)
	var stored paasv1beta1.Build
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuild}, &stored))
	require.NotEmpty(t, stored.Annotations[paasv1beta1.AnnotationBuildFunctionDeployFailed])
}

func TestDeployer_GitHubInstallationUnavailableReasonReachesTheFunctionFailedEvent(t *testing.T) {
	// Arrange
	rec := &recordedEvents{}
	b := failedDeployBuild(t)
	b.Status.Conditions = []metav1.Condition{{Type: paasv1beta1.ConditionBuildSucceeded, Status: metav1.ConditionFalse, Reason: "GitHubInstallationUnavailable", Message: "installation suspended"}}
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), b)
	d := function.NewDeployer(c, function.WithDeployNotifier(rec))

	// Act
	err := d.DeployFromBuild(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuild})

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.JSONEq(t, `{"function_id":"`+testFunction+`","build_id":"`+testBuild+`","reason":"GitHubInstallationUnavailable","message":"installation suspended"}`, rec.events[0].Payload)
}

func TestService_DeployFunction_PassesTheRequestIDToTheBuild(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{}
	in := deployInput()
	in.RequestID = "req-1"

	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, "req-1", trigger.got.RequestID)
	require.Equal(t, "deploy-function", trigger.got.RequestScope)
}
