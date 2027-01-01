package function_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/services/function"
)

func inlineBuildSource() *buildv1.BuildSource {
	return &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{Files: []*buildv1.InlineFile{
		{Path: "index.js", Content: "exports.hello = () => 'hi'"},
		{Path: "package.json", Content: "{}"},
	}}}}
}

// inlineBuild is a succeeded Build whose source is the two files above.
func inlineBuild(name string) *paasv1beta1.Build {
	b := succeededBuild(name)
	b.Spec.Source = paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceInline, Inline: &paasv1beta1.InlineSource{Files: []paasv1beta1.InlineFile{
		{Path: "index.js", Content: "exports.hello = () => 'hi'"},
		{Path: "package.json", Content: "{}"},
	}}}
	b.Spec.BuildEnv = []paasv1beta1.BuildEnvVar{
		{Name: "GOOGLE_FUNCTION_TARGET", Value: "hello"},
		{Name: "GOOGLE_RUNTIME", Value: "nodejs"},
	}
	return b
}

func versionOf(name, functionID, buildRef, entryPoint string) *paasv1beta1.FunctionVersion {
	v := existingVersion(name, functionID, time.Unix(100, 0))
	v.Spec.BuildRef = buildRef
	v.Spec.EntryPoint = entryPoint
	return v
}

func activeFunction(versionID string) *paasv1beta1.Function {
	fn := functionWithUID()
	fn.Spec.ActiveVersionRef = versionID
	return fn
}

// --- DeployFunction with an inline source ---

func TestService_DeployFunction_PassesAnInlineSourceToTheBuildWithTheFrameworkTarget(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{}
	in := deployInput()
	in.Source = inlineBuildSource()

	// Act
	res, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, testBuild, res.BuildID)
	require.Equal(t, paasv1beta1.BuildSourceInline, trigger.got.Source.Type)
	require.Equal(t, []paasv1beta1.InlineFile{
		{Path: "index.js", Content: "exports.hello = () => 'hi'"},
		{Path: "package.json", Content: "{}"},
	}, trigger.got.Source.Inline.Files)
	require.Equal(t, paasv1beta1.BuilderBuildpacks, trigger.got.Builder)
	require.Equal(t, paasv1beta1.BuildpacksProfileFunction, trigger.got.BuildpacksProfile)
	require.ElementsMatch(t, []paasv1beta1.BuildEnvVar{
		{Name: "GOOGLE_FUNCTION_TARGET", Value: "handler"},
		{Name: "GOOGLE_FUNCTION_SIGNATURE_TYPE", Value: "http"},
		{Name: "GOOGLE_RUNTIME", Value: "nodejs"},
	}, trigger.got.BuildEnv)
}

func TestService_DeployFunction_InlineSourceNeedsAnEntryPointAndARuntime(t *testing.T) {
	tests := map[string]func(*function.DeployInput){
		"no entry point":      func(in *function.DeployInput) { in.EntryPoint = "" },
		"no runtime":          func(in *function.DeployInput) { in.Runtime = "" },
		"unsupported runtime": func(in *function.DeployInput) { in.Runtime = "ruby" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			c := newClient(t, readyEnvironment(testProject), functionWithUID())
			trigger := &fakeBuildTrigger{}
			in := deployInput()
			in.Source = inlineBuildSource()
			mutate(&in)

			_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), in)

			require.ErrorIs(t, err, function.ErrInvalidArgument)
			require.Zero(t, trigger.calls)
		})
	}
}

func TestService_DeployFunction_AcceptsAGoInlineSource(t *testing.T) {
	// A Go function is a plain net/http handler with no Functions Framework, so it
	// needs no go.sum and fits the inline limit.
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{}
	in := deployInput()
	in.Source = inlineBuildSource()
	in.Runtime = "go"

	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, 1, trigger.calls)
}

// --- GetFunctionSource ---

func TestService_GetFunctionSource_ReturnsTheFilesRuntimeAndEntryPointOfAVersion(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), activeFunction(""), inlineBuild(testBuild), versionOf(testVersion, testFunction, testBuild, "hello"))

	// Act
	got, err := newService(c).GetFunctionSource(context.Background(), testProject, testEnvID, testFunction, testVersion)

	// Assert
	require.NoError(t, err)
	require.Equal(t, function.SourceResult{
		VersionID: testVersion, Runtime: "nodejs", EntryPoint: "hello",
		Files: []paasv1beta1.InlineFile{
			{Path: "index.js", Content: "exports.hello = () => 'hi'"},
			{Path: "package.json", Content: "{}"},
		},
	}, got)
}

func TestService_GetFunctionSource_WithoutAVersionIdReadsTheActiveVersion(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), activeFunction(testVersion), inlineBuild(testBuild), versionOf(testVersion, testFunction, testBuild, "hello"))

	got, err := newService(c).GetFunctionSource(context.Background(), testProject, testEnvID, testFunction, "")

	require.NoError(t, err)
	require.Equal(t, testVersion, got.VersionID)
	require.Len(t, got.Files, 2)
}

func TestService_GetFunctionSource_FailsWhenThereIsNoInlineSourceToShow(t *testing.T) {
	tests := map[string]struct {
		objs      []client.Object
		versionID string
		want      error
	}{
		"no active version": {
			objs: []client.Object{readyEnvironment(testProject), activeFunction("")},
			want: function.ErrNoInlineSource,
		},
		"version built from git": {
			objs:      []client.Object{readyEnvironment(testProject), activeFunction(""), succeededBuild(testBuild), versionOf(testVersion, testFunction, testBuild, "hello")},
			versionID: testVersion,
			want:      function.ErrNoInlineSource,
		},
		"build already deleted": {
			objs:      []client.Object{readyEnvironment(testProject), activeFunction(""), versionOf(testVersion, testFunction, testBuild, "hello")},
			versionID: testVersion,
			want:      function.ErrBuildNotFound,
		},
		"version of another function": {
			objs:      []client.Object{readyEnvironment(testProject), activeFunction(""), inlineBuild(testBuild), versionOf(testVersion, "fn-bbbbbbbbbb", testBuild, "hello")},
			versionID: testVersion,
			want:      function.ErrVersionNotFound,
		},
		"missing version": {
			objs:      []client.Object{readyEnvironment(testProject), activeFunction("")},
			versionID: testVersion,
			want:      function.ErrVersionNotFound,
		},
		"missing function": {
			objs:      []client.Object{readyEnvironment(testProject)},
			versionID: testVersion,
			want:      function.ErrFunctionNotFound,
		},
		"malformed version id": {
			objs:      []client.Object{readyEnvironment(testProject), activeFunction("")},
			versionID: testFunction,
			want:      function.ErrInvalidArgument,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := newClient(t, tt.objs...)

			_, err := newService(c).GetFunctionSource(context.Background(), testProject, testEnvID, testFunction, tt.versionID)

			require.ErrorIs(t, err, tt.want)
		})
	}
}

func TestService_GetFunctionSource_HidesAnEnvironmentOfAnotherProject(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), activeFunction(testVersion), inlineBuild(testBuild), versionOf(testVersion, testFunction, testBuild, "hello"))

	_, err := newService(c).GetFunctionSource(context.Background(), "proj-other", testEnvID, testFunction, testVersion)

	require.ErrorIs(t, err, function.ErrFunctionNotFound)
}

func TestService_GetFunctionSource_ReturnsACopyThatDoesNotAliasTheStoredBuild(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), activeFunction(testVersion), inlineBuild(testBuild), versionOf(testVersion, testFunction, testBuild, "hello"))
	svc := newService(c)
	first, err := svc.GetFunctionSource(context.Background(), testProject, testEnvID, testFunction, testVersion)
	require.NoError(t, err)

	first.Files[0].Content = "changed by the caller"
	second, err := svc.GetFunctionSource(context.Background(), testProject, testEnvID, testFunction, testVersion)

	require.NoError(t, err)
	require.Equal(t, "exports.hello = () => 'hi'", second.Files[0].Content)
}

// --- GetFunctionSource RPC ---

func TestServer_GetFunctionSource_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{source: function.SourceResult{
		VersionID: testVersion, Runtime: "python", EntryPoint: "hello",
		Files: []paasv1beta1.InlineFile{{Path: "main.py", Content: "def hello(r): return 'hi'"}},
	}}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetFunctionSource(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.GetFunctionSourceRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction, FunctionVersionId: testVersion,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{testProject, testEnvID, testFunction, testVersion}, []string{ops.gotProject, ops.gotEnv, ops.gotFunctionID, ops.gotVersionID})
	require.Equal(t, testVersion, resp.GetFunctionVersionId())
	require.Equal(t, "python", resp.GetRuntime())
	require.Equal(t, "hello", resp.GetEntryPoint())
	require.Len(t, resp.GetFiles(), 1)
	require.Equal(t, "main.py", resp.GetFiles()[0].GetPath())
	require.Equal(t, "def hello(r): return 'hi'", resp.GetFiles()[0].GetContent())
}

func TestServer_GetFunctionSource_MapsAMissingInlineSourceToFailedPrecondition(t *testing.T) {
	ops := &fakeFunctionOps{err: function.ErrNoInlineSource}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.GetFunctionSource(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.GetFunctionSourceRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
