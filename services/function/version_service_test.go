package function_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/services/function"
)

const testBuild = "bld-aaaaaaaaaa"

func succeededBuild(name string) *paasv1beta1.Build {
	return &paasv1beta1.Build{
		Name: name, Namespace: testNS,
		Status: paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseSucceeded, ImageRef: "registry.test/app@sha256:abc"},
	}
}

func functionWithUID() *paasv1beta1.Function {
	fn := existingFunction(testFunction, "thumbs")
	fn.UID = types.UID("fn-uid-1")
	return fn
}

func existingVersion(name, functionID string, created time.Time) *paasv1beta1.FunctionVersion {
	return &paasv1beta1.FunctionVersion{
		Name: name, Namespace: testNS, CreationTimestamp: metav1.NewTime(created),
		Labels: map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID, paasv1beta1.LabelFunctionID: functionID},
		Spec:   paasv1beta1.FunctionVersionSpec{FunctionRef: functionID, BuildRef: testBuild},
	}
}

func versionInput() function.CreateVersionInput {
	return function.CreateVersionInput{ProjectID: testProject, EnvironmentID: testEnvID, FunctionID: testFunction, BuildID: testBuild, EntryPoint: "handler"}
}

// --- CreateFunctionVersion ---

func TestService_CreateFunctionVersion_CreatesAnImmutableVersionOwnedByTheFunction(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), succeededBuild(testBuild))
	in := versionInput()
	in.ConfigRef = "cfg-1"
	in.Container = paasv1beta1.FunctionContainerSpec{Command: []string{"run"}, Args: []string{"--x"}, Env: []paasv1beta1.EnvVar{{Name: "A", Value: "1"}}}

	// Act
	v, err := newService(c).CreateFunctionVersion(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.True(t, workloadid.Valid(workloadid.FunctionVersion, v.Name), "name %q", v.Name)
	require.Equal(t, testNS, v.Namespace)
	require.Equal(t, testProject, v.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, testEnvID, v.Labels[paasv1beta1.LabelEnvironmentID])
	require.Equal(t, testFunction, v.Labels[paasv1beta1.LabelFunctionID])
	require.Len(t, v.OwnerReferences, 1)
	require.Equal(t, "Function", v.OwnerReferences[0].Kind)
	require.Equal(t, testFunction, v.OwnerReferences[0].Name)
	require.Equal(t, types.UID("fn-uid-1"), v.OwnerReferences[0].UID)
	var stored paasv1beta1.FunctionVersion
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: v.Name}, &stored))
	require.Equal(t, paasv1beta1.FunctionVersionSpec{
		FunctionRef: testFunction, BuildRef: testBuild, EntryPoint: "handler", ConfigRef: "cfg-1", Container: in.Container,
	}, stored.Spec)
}

func TestService_CreateFunctionVersion_DoesNotActivateTheVersion(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), succeededBuild(testBuild))

	// Act
	_, err := newService(c).CreateFunctionVersion(context.Background(), versionInput())

	// Assert
	require.NoError(t, err)
	var fn paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &fn))
	require.Empty(t, fn.Spec.ActiveVersionRef)
}

func TestService_CreateFunctionVersion_HidesAFunctionThatIsNotReachable(t *testing.T) {
	tests := map[string]struct {
		objs      []client.Object
		projectID string
	}{
		"missing function":             {objs: []client.Object{readyEnvironment(testProject), succeededBuild(testBuild)}, projectID: testProject},
		"environment of other project": {objs: []client.Object{readyEnvironment(testProject), functionWithUID(), succeededBuild(testBuild)}, projectID: "proj-other"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, tt.objs...)
			in := versionInput()
			in.ProjectID = tt.projectID

			// Act
			_, err := newService(c).CreateFunctionVersion(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, function.ErrFunctionNotFound)
		})
	}
}

func TestService_CreateFunctionVersion_ChecksTheBuild(t *testing.T) {
	standalone := succeededBuild(testBuild)
	forApplication := succeededBuild(testBuild)
	forApplication.Spec.ApplicationRef = "app-aaaaaaaaaa"
	running := succeededBuild(testBuild)
	running.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseRunning}
	noImage := succeededBuild(testBuild)
	noImage.Status.ImageRef = ""
	failed := succeededBuild(testBuild)
	failed.Status = paasv1beta1.BuildStatus{Phase: paasv1beta1.BuildPhaseFailed}
	tests := map[string]struct {
		build *paasv1beta1.Build
		want  error
	}{
		"missing build":                 {build: nil, want: function.ErrBuildNotFound},
		"running build":                 {build: running, want: function.ErrBuildNotSucceeded},
		"failed build":                  {build: failed, want: function.ErrBuildNotSucceeded},
		"succeeded build without image": {build: noImage, want: function.ErrBuildNotSucceeded},
		"build made for an application": {build: forApplication, want: function.ErrInvalidArgument},
		"standalone succeeded build":    {build: standalone, want: nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			objs := []client.Object{readyEnvironment(testProject), functionWithUID()}
			if tt.build != nil {
				objs = append(objs, tt.build)
			}
			c := newClient(t, objs...)

			// Act
			_, err := newService(c).CreateFunctionVersion(context.Background(), versionInput())

			// Assert
			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
			var list paasv1beta1.FunctionVersionList
			require.NoError(t, c.List(context.Background(), &list))
			require.Empty(t, list.Items, "a refused create must leave nothing behind")
		})
	}
}

func TestService_CreateFunctionVersion_RejectsInvalidInput(t *testing.T) {
	with := func(mutate func(*function.CreateVersionInput)) function.CreateVersionInput {
		in := versionInput()
		mutate(&in)
		return in
	}
	tests := map[string]function.CreateVersionInput{
		"malformed function id":  with(func(in *function.CreateVersionInput) { in.FunctionID = "app-aaaaaaaaaa" }),
		"malformed build id":     with(func(in *function.CreateVersionInput) { in.BuildID = "rel-aaaaaaaaaa" }),
		"entry point with space": with(func(in *function.CreateVersionInput) { in.EntryPoint = "my handler" }),
		"entry point with shell": with(func(in *function.CreateVersionInput) { in.EntryPoint = "h;rm -rf /" }),
		"entry point too long":   with(func(in *function.CreateVersionInput) { in.EntryPoint = strings.Repeat("h", 129) }),
		"config ref not a label": with(func(in *function.CreateVersionInput) { in.ConfigRef = "Not_A_Label" }),
		"config ref too long":    with(func(in *function.CreateVersionInput) { in.ConfigRef = strings.Repeat("c", 64) }),
		"too many command words": with(func(in *function.CreateVersionInput) { in.Container.Command = make([]string, 65) }),
		"too many args":          with(func(in *function.CreateVersionInput) { in.Container.Args = make([]string, 65) }),
		"arg too long":           with(func(in *function.CreateVersionInput) { in.Container.Args = []string{strings.Repeat("a", 4097)} }),
		"bad env name": with(func(in *function.CreateVersionInput) {
			in.Container.Env = []paasv1beta1.EnvVar{{Name: "1BAD", Value: "x"}}
		}),
		"reserved env name": with(func(in *function.CreateVersionInput) {
			in.Container.Env = []paasv1beta1.EnvVar{{Name: "MINERVA_PROJECT_ID", Value: "p2"}}
		}),
		"duplicate env name": with(func(in *function.CreateVersionInput) {
			in.Container.Env = []paasv1beta1.EnvVar{{Name: "A", Value: "1"}, {Name: "A", Value: "2"}}
		}),
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), functionWithUID(), succeededBuild(testBuild))

			// Act
			_, err := newService(c).CreateFunctionVersion(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, function.ErrInvalidArgument)
		})
	}
}

func TestService_CreateFunctionVersion_AllowsAnEmptyEntryPointForACustomImage(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), succeededBuild(testBuild))
	in := versionInput()
	in.EntryPoint = ""

	// Act
	v, err := newService(c).CreateFunctionVersion(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Empty(t, v.Spec.EntryPoint)
}

func TestService_CreateFunctionVersion_MarksTheVersionFailedWhenItsBuildIsDeletedMidCreate(t *testing.T) {
	// Arrange: the Build's retention GC removes the Build right after the version is written.
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	build := succeededBuild(testBuild)
	c := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(readyEnvironment(testProject), functionWithUID(), build).
		WithStatusSubresource(&paasv1beta1.FunctionVersion{}).
		WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if err := cl.Create(ctx, obj, opts...); err != nil {
				return err
			}
			if _, ok := obj.(*paasv1beta1.FunctionVersion); ok {
				return cl.Delete(ctx, build)
			}
			return nil
		}}).Build()

	// Act
	_, err := newService(c).CreateFunctionVersion(context.Background(), versionInput())

	// Assert
	require.ErrorIs(t, err, function.ErrBuildNotFound)
	var list paasv1beta1.FunctionVersionList
	require.NoError(t, c.List(context.Background(), &list))
	require.Len(t, list.Items, 1)
	require.Equal(t, paasv1beta1.FunctionVersionFailed, list.Items[0].Status.Phase)
}

// --- DeployFunction ---

func TestService_DeployFunction_IsNotImplementedUntilTheFunctionsFrameworkBuilderLands(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())

	// Act
	_, err := newService(c).DeployFunction(context.Background(), function.DeployInput{
		ProjectID: testProject, EnvironmentID: testEnvID, FunctionID: testFunction,
	})

	// Assert: callers are pointed at CreateFunctionVersion + ActivateFunctionVersion meanwhile.
	require.ErrorIs(t, err, function.ErrNotImplemented)
	require.ErrorContains(t, err, "CreateFunctionVersion")
	var builds paasv1beta1.BuildList
	require.NoError(t, c.List(context.Background(), &builds))
	require.Empty(t, builds.Items, "a refused deploy must not start a build")
}

// --- GetFunctionVersion ---

func TestService_GetFunctionVersion_ReturnsTheVersion(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingVersion(testVersion, testFunction, time.Unix(100, 0)))

	// Act
	v, err := newService(c).GetFunctionVersion(context.Background(), testProject, testEnvID, testVersion)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testVersion, v.Name)
}

func TestService_GetFunctionVersion_HidesWhatIsNotReachable(t *testing.T) {
	tests := map[string]struct {
		objs      []client.Object
		projectID string
		id        string
		want      error
	}{
		"missing version":              {objs: []client.Object{readyEnvironment(testProject)}, projectID: testProject, id: testVersion, want: function.ErrVersionNotFound},
		"environment of other project": {objs: []client.Object{readyEnvironment(testProject), existingVersion(testVersion, testFunction, time.Unix(1, 0))}, projectID: "proj-other", id: testVersion, want: function.ErrVersionNotFound},
		"no environment CRD":           {projectID: testProject, id: testVersion, want: function.ErrVersionNotFound},
		"malformed version id":         {objs: []client.Object{readyEnvironment(testProject)}, projectID: testProject, id: testFunction, want: function.ErrInvalidArgument},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, tt.objs...)

			// Act
			_, err := newService(c).GetFunctionVersion(context.Background(), tt.projectID, testEnvID, tt.id)

			// Assert
			require.ErrorIs(t, err, tt.want)
		})
	}
}

// --- ListFunctionVersions ---

func TestService_ListFunctionVersions_PagesNewestFirstAndOnlyForThatFunction(t *testing.T) {
	// Arrange
	base := time.Unix(1_700_000_000, 0)
	c := newClient(t, readyEnvironment(testProject), functionWithUID(),
		existingVersion("fnv-1111111111", testFunction, base),
		existingVersion("fnv-2222222222", testFunction, base.Add(time.Minute)),
		existingVersion("fnv-3333333333", testFunction, base.Add(2*time.Minute)),
		existingVersion("fnv-4444444444", "fn-otherfunc0", base.Add(3*time.Minute)))
	s := newService(c)

	// Act
	first, token, err := s.ListFunctionVersions(context.Background(), testProject, testEnvID, testFunction, 2, "")
	require.NoError(t, err)
	second, nextToken, err := s.ListFunctionVersions(context.Background(), testProject, testEnvID, testFunction, 2, token)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"fnv-3333333333", "fnv-2222222222"}, []string{first[0].Name, first[1].Name})
	require.NotEmpty(t, token)
	require.Len(t, second, 1)
	require.Equal(t, "fnv-1111111111", second[0].Name)
	require.Empty(t, nextToken)
}

func TestService_ListFunctionVersions_BreaksTiesInCreationTimeByName(t *testing.T) {
	// Arrange: Kubernetes timestamps have one-second resolution, so ties are normal.
	same := time.Unix(1_700_000_000, 0)
	c := newClient(t, readyEnvironment(testProject), functionWithUID(),
		existingVersion("fnv-aaaaaaaaaa", testFunction, same), existingVersion("fnv-bbbbbbbbbb", testFunction, same), existingVersion("fnv-cccccccccc", testFunction, same))
	s := newService(c)

	// Act
	var names []string
	token := ""
	for range 5 {
		page, next, err := s.ListFunctionVersions(context.Background(), testProject, testEnvID, testFunction, 1, token)
		require.NoError(t, err)
		for _, v := range page {
			names = append(names, v.Name)
		}
		if next == "" {
			break
		}
		token = next
	}

	// Assert: every version appears exactly once.
	require.ElementsMatch(t, []string{"fnv-aaaaaaaaaa", "fnv-bbbbbbbbbb", "fnv-cccccccccc"}, names)
}

func TestService_ListFunctionVersions_UnknownFunctionIsNotFound(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	_, _, err := newService(c).ListFunctionVersions(context.Background(), testProject, testEnvID, testFunction, 0, "")

	// Assert
	require.ErrorIs(t, err, function.ErrFunctionNotFound)
}

func TestService_ListFunctionVersions_RejectsAMalformedPageToken(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())

	// Act
	_, _, err := newService(c).ListFunctionVersions(context.Background(), testProject, testEnvID, testFunction, 0, "%%%")

	// Assert
	require.ErrorIs(t, err, function.ErrInvalidArgument)
}

// --- ActivateFunctionVersion ---

func TestService_ActivateFunctionVersion_SetsTheActiveVersion(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), existingVersion(testVersion, testFunction, time.Unix(1, 0)))

	// Act
	fn, err := newService(c).ActivateFunctionVersion(context.Background(), testProject, testEnvID, testFunction, testVersion)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testVersion, fn.Spec.ActiveVersionRef)
	var stored paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &stored))
	require.Equal(t, testVersion, stored.Spec.ActiveVersionRef)
}

func TestService_ActivateFunctionVersion_RollsBackToAnOlderVersion(t *testing.T) {
	// Arrange
	current := functionWithUID()
	current.Spec.ActiveVersionRef = "fnv-2222222222"
	c := newClient(t, readyEnvironment(testProject), current,
		existingVersion("fnv-1111111111", testFunction, time.Unix(1, 0)), existingVersion("fnv-2222222222", testFunction, time.Unix(2, 0)))

	// Act
	fn, err := newService(c).ActivateFunctionVersion(context.Background(), testProject, testEnvID, testFunction, "fnv-1111111111")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "fnv-1111111111", fn.Spec.ActiveVersionRef)
}

func TestService_ActivateFunctionVersion_IsIdempotent(t *testing.T) {
	// Arrange
	current := functionWithUID()
	current.Spec.ActiveVersionRef = testVersion
	current.ResourceVersion = "7"
	c := newClient(t, readyEnvironment(testProject), current, existingVersion(testVersion, testFunction, time.Unix(1, 0)))

	// Act
	fn, err := newService(c).ActivateFunctionVersion(context.Background(), testProject, testEnvID, testFunction, testVersion)

	// Assert: no write happened, so the resource version is untouched.
	require.NoError(t, err)
	require.Equal(t, testVersion, fn.Spec.ActiveVersionRef)
	var stored paasv1beta1.Function
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testFunction}, &stored))
	require.Equal(t, "7", stored.ResourceVersion)
}

func TestService_ActivateFunctionVersion_RefusesWhatIsNotThisFunctionsVersion(t *testing.T) {
	tests := map[string]struct {
		objs      []client.Object
		versionID string
		want      error
	}{
		"missing version":             {objs: []client.Object{readyEnvironment(testProject), functionWithUID()}, versionID: testVersion, want: function.ErrVersionNotFound},
		"version of another function": {objs: []client.Object{readyEnvironment(testProject), functionWithUID(), existingVersion(testVersion, "fn-otherfunc0", time.Unix(1, 0))}, versionID: testVersion, want: function.ErrVersionNotFound},
		"missing function":            {objs: []client.Object{readyEnvironment(testProject), existingVersion(testVersion, testFunction, time.Unix(1, 0))}, versionID: testVersion, want: function.ErrFunctionNotFound},
		"malformed version id":        {objs: []client.Object{readyEnvironment(testProject), functionWithUID()}, versionID: "rel-aaaaaaaaaa", want: function.ErrInvalidArgument},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, tt.objs...)

			// Act
			_, err := newService(c).ActivateFunctionVersion(context.Background(), testProject, testEnvID, testFunction, tt.versionID)

			// Assert
			require.ErrorIs(t, err, tt.want)
			var list paasv1beta1.FunctionList
			require.NoError(t, c.List(context.Background(), &list))
			for _, f := range list.Items {
				require.Empty(t, f.Spec.ActiveVersionRef, "a refused activation must not change the function")
			}
		})
	}
}

func TestService_CreateFunctionVersion_ARetryWithTheSameRequestIDReturnsTheFirstVersion(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), functionWithUID(), succeededBuild(testBuild))
	svc := newService(c)
	in := versionInput()
	in.RequestID = "retry-1"

	first, err := svc.CreateFunctionVersion(context.Background(), in)
	require.NoError(t, err)
	again, err := svc.CreateFunctionVersion(context.Background(), in)
	require.NoError(t, err)

	require.True(t, workloadid.Valid(workloadid.FunctionVersion, first.Name))
	require.Equal(t, first.Name, again.Name)
}
