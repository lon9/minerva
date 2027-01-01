package function_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/services/function"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

const (
	testProject  = "proj-1"
	testEnvID    = "env-uuid-1"
	testFunction = "fn-aaaaaaaaaa"
	testVersion  = "fnv-aaaaaaaaaa"
)

// fakeFunctionOps records the calls the Connect handler forwards.
type fakeFunctionOps struct {
	fn       *paasv1beta1.Function
	fns      []paasv1beta1.Function
	version  *paasv1beta1.FunctionVersion
	versions []paasv1beta1.FunctionVersion
	next     string
	deploy   function.DeployResult
	source   function.SourceResult
	err      error

	calls         int
	gotCreate     function.CreateInput
	gotUpdate     function.UpdateInput
	gotVersion    function.CreateVersionInput
	gotDeploy     function.DeployInput
	gotProject    string
	gotEnv        string
	gotFunctionID string
	gotVersionID  string
	gotPageSize   int
	gotToken      string
	gotName       string
}

func (f *fakeFunctionOps) CreateFunction(_ context.Context, in function.CreateInput) (*paasv1beta1.Function, error) {
	f.calls++
	f.gotCreate = in
	return f.fn, f.err
}

func (f *fakeFunctionOps) GetFunction(_ context.Context, projectID, envID, functionID string) (*paasv1beta1.Function, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotFunctionID = projectID, envID, functionID
	return f.fn, f.err
}

func (f *fakeFunctionOps) ListFunctions(_ context.Context, projectID, envID, name string, pageSize int, token string) ([]paasv1beta1.Function, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotName, f.gotPageSize, f.gotToken = projectID, envID, name, pageSize, token
	return f.fns, f.next, f.err
}

func (f *fakeFunctionOps) UpdateFunction(_ context.Context, in function.UpdateInput) (*paasv1beta1.Function, error) {
	f.calls++
	f.gotUpdate = in
	return f.fn, f.err
}

func (f *fakeFunctionOps) DeleteFunction(_ context.Context, projectID, envID, functionID string) error {
	f.calls++
	f.gotProject, f.gotEnv, f.gotFunctionID = projectID, envID, functionID
	return f.err
}

func (f *fakeFunctionOps) CreateFunctionVersion(_ context.Context, in function.CreateVersionInput) (*paasv1beta1.FunctionVersion, error) {
	f.calls++
	f.gotVersion = in
	return f.version, f.err
}

func (f *fakeFunctionOps) GetFunctionVersion(_ context.Context, projectID, envID, versionID string) (*paasv1beta1.FunctionVersion, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotVersionID = projectID, envID, versionID
	return f.version, f.err
}

func (f *fakeFunctionOps) ListFunctionVersions(_ context.Context, projectID, envID, functionID string, pageSize int, token string) ([]paasv1beta1.FunctionVersion, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotFunctionID, f.gotPageSize, f.gotToken = projectID, envID, functionID, pageSize, token
	return f.versions, f.next, f.err
}

func (f *fakeFunctionOps) ActivateFunctionVersion(_ context.Context, projectID, envID, functionID, versionID string) (*paasv1beta1.Function, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotFunctionID, f.gotVersionID = projectID, envID, functionID, versionID
	return f.fn, f.err
}

func (f *fakeFunctionOps) DeployFunction(_ context.Context, in function.DeployInput) (function.DeployResult, error) {
	f.calls++
	f.gotDeploy = in
	return f.deploy, f.err
}

func (f *fakeFunctionOps) GetFunctionSource(_ context.Context, projectID, envID, functionID, versionID string) (function.SourceResult, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotFunctionID, f.gotVersionID = projectID, envID, functionID, versionID
	return f.source, f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleFunction() *paasv1beta1.Function {
	return &paasv1beta1.Function{
		Name: testFunction, Namespace: "env-" + testEnvID,
		Labels:            map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID},
		CreationTimestamp: metav1.NewTime(time.Unix(7000, 0)),
		Spec: paasv1beta1.FunctionSpec{
			DisplayName: "thumbnailer", Name: "thumbs", ActiveVersionRef: testVersion,
			Concurrency: 4, TimeoutSeconds: 60,
			Scaling:    paasv1beta1.FunctionScaling{MinInstances: 1, MaxInstances: 8},
			Resources:  &paasv1beta1.ResourceSpec{Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("512Mi")}},
			Invocation: paasv1beta1.FunctionInvocation{Auth: paasv1beta1.FunctionAuthPublic},
			Schedules:  []paasv1beta1.FunctionSchedule{{Name: "nightly", Cron: "0 3 * * *", Method: "POST", Path: "/run"}},
		},
		Status: paasv1beta1.FunctionStatus{
			CurrentVersionRef: "fnv-bbbbbbbbbb", Hostname: "thumbs-abc123.apps.example.test",
			Conditions: []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "VersionReady", Message: "ok"}},
		},
	}
}

func sampleVersion() *paasv1beta1.FunctionVersion {
	return &paasv1beta1.FunctionVersion{
		Name: testVersion, Namespace: "env-" + testEnvID,
		Labels:            map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID},
		CreationTimestamp: metav1.NewTime(time.Unix(8000, 0)),
		Spec: paasv1beta1.FunctionVersionSpec{
			FunctionRef: testFunction, BuildRef: "bld-aaaaaaaaaa", EntryPoint: "handler", ConfigRef: "cfg-1",
			Container: paasv1beta1.FunctionContainerSpec{Command: []string{"run"}, Args: []string{"--x"}, Env: []paasv1beta1.EnvVar{{Name: "A", Value: "1"}}},
		},
		Status: paasv1beta1.FunctionVersionStatus{Phase: paasv1beta1.FunctionVersionReady},
	}
}

func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*function.Server) error
	}{
		{"CreateFunction", "function.functions.create", func(s *function.Server) error {
			_, err := s.CreateFunction(connecttest.WithRequest(t, ctx, withCaller(&functionv1.CreateFunctionRequest{ProjectId: testProject})))
			return err
		}},
		{"GetFunction", "function.functions.read", func(s *function.Server) error {
			_, err := s.GetFunction(connecttest.WithRequest(t, ctx, withCaller(&functionv1.GetFunctionRequest{ProjectId: testProject})))
			return err
		}},
		{"ListFunctions", "function.functions.read", func(s *function.Server) error {
			_, err := s.ListFunctions(connecttest.WithRequest(t, ctx, withCaller(&functionv1.ListFunctionsRequest{ProjectId: testProject})))
			return err
		}},
		{"UpdateFunction", "function.functions.update", func(s *function.Server) error {
			_, err := s.UpdateFunction(connecttest.WithRequest(t, ctx, withCaller(&functionv1.UpdateFunctionRequest{ProjectId: testProject})))
			return err
		}},
		{"DeleteFunction", "function.functions.delete", func(s *function.Server) error {
			_, err := s.DeleteFunction(connecttest.WithRequest(t, ctx, withCaller(&functionv1.DeleteFunctionRequest{ProjectId: testProject})))
			return err
		}},
		{"CreateFunctionVersion", "function.versions.create", func(s *function.Server) error {
			_, err := s.CreateFunctionVersion(connecttest.WithRequest(t, ctx, withCaller(&functionv1.CreateFunctionVersionRequest{ProjectId: testProject})))
			return err
		}},
		{"GetFunctionVersion", "function.versions.read", func(s *function.Server) error {
			_, err := s.GetFunctionVersion(connecttest.WithRequest(t, ctx, withCaller(&functionv1.GetFunctionVersionRequest{ProjectId: testProject})))
			return err
		}},
		{"ListFunctionVersions", "function.versions.read", func(s *function.Server) error {
			_, err := s.ListFunctionVersions(connecttest.WithRequest(t, ctx, withCaller(&functionv1.ListFunctionVersionsRequest{ProjectId: testProject})))
			return err
		}},
		{"ActivateFunctionVersion", "function.versions.update", func(s *function.Server) error {
			_, err := s.ActivateFunctionVersion(connecttest.WithRequest(t, ctx, withCaller(&functionv1.ActivateFunctionVersionRequest{ProjectId: testProject})))
			return err
		}},
		{"DeployFunction", "function.versions.create", func(s *function.Server) error {
			_, err := s.DeployFunction(connecttest.WithRequest(t, ctx, withCaller(&functionv1.DeployFunctionRequest{ProjectId: testProject})))
			return err
		}},
		{"GetFunctionSource", "function.sources.read", func(s *function.Server) error {
			_, err := s.GetFunctionSource(connecttest.WithRequest(t, ctx, withCaller(&functionv1.GetFunctionSourceRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeFunctionOps{fn: sampleFunction(), version: sampleVersion()}
			authz := authztest.NewDenyAllPermissionChecker()

			// Act
			err := tc.call(function.NewServer(ops, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
			require.Zero(t, ops.calls, "the service must not be reached when permission is denied")
		})
	}
}

func TestServer_DeployFunction_NeedsTheActivationPermissionToo(t *testing.T) {
	// Arrange: may create a version, but not put one into service
	ops := &fakeFunctionOps{fn: sampleFunction(), version: sampleVersion()}
	s := function.NewServer(ops, authztest.NewAllowOnlyPermissionChecker(function.PermissionVersionsCreate))

	// Act
	_, err := s.DeployFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.DeployFunctionRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_FailsClosedWhenPermissionCheckErrors(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	authz := &authztest.FakePermissionChecker{Err: errors.New("authz down")}

	// Act
	_, err := function.NewServer(ops, authz).GetFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.GetFunctionRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"function not found", function.ErrFunctionNotFound, connect.CodeNotFound},
		{"version not found", function.ErrVersionNotFound, connect.CodeNotFound},
		{"build not found", function.ErrBuildNotFound, connect.CodeNotFound},
		{"environment not found", envensure.ErrEnvironmentNotFound, connect.CodeNotFound},
		{"invalid argument", function.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"name taken", function.ErrNameTaken, connect.CodeAlreadyExists},
		{"immutable field", fieldmask.ErrImmutable, connect.CodeFailedPrecondition},
		{"etag mismatch", etag.ErrMismatch, connect.CodeAborted},
		{"etag missing", etag.ErrRequired, connect.CodeInvalidArgument},
		{"quota exceeded", function.ErrQuotaExceeded, connect.CodeResourceExhausted},
		{"project not active", function.ErrProjectNotActive, connect.CodeFailedPrecondition},
		{"build not succeeded", function.ErrBuildNotSucceeded, connect.CodeFailedPrecondition},
		{"no inline source", function.ErrNoInlineSource, connect.CodeFailedPrecondition},
		{"conflict", function.ErrConflict, connect.CodeAborted},
		{"not implemented", function.ErrNotImplemented, connect.CodeUnimplemented},
		{"namespace not ready", &envensure.NamespaceNotReadyError{Reason: "Pending", Message: "waiting"}, connect.CodeUnavailable},
		{"corrupted environment CRD", envensure.ErrProjectMismatch, connect.CodeInternal},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeFunctionOps{err: tc.err}
			s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.GetFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.GetFunctionRequest{ProjectId: testProject})))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_CreateFunction_NamespaceNotReadyExplainsWhy(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{err: &envensure.NamespaceNotReadyError{Reason: "QuotaFailed", Message: "boom"}}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionRequest{ProjectId: testProject})))

	// Assert: the reason reaches the caller so a stuck Orchestrator is diagnosable.
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.ErrorContains(t, err, "QuotaFailed")
}

func TestServer_CreateFunction_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	authz := authztest.NewAllowAllPermissionChecker()
	s := function.NewServer(ops, authz)

	// Act
	resp, err := s.CreateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, Name: "thumbs",
		Settings: &functionv1.FunctionSettings{
			DisplayName: "thumbnailer", Concurrency: 4, TimeoutSeconds: 60,
			Scaling:        &functionv1.FunctionScaling{MinInstances: 1, MaxInstances: 8},
			Resources:      &applicationv1.ResourceRequirements{Limits: &applicationv1.ResourceQuantities{Memory: "512Mi"}},
			InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC,
			Schedules:      []*functionv1.FunctionSchedule{{Name: "nightly", Cron: "0 3 * * *", Method: "POST", Path: "/run"}},
		},
	})))

	// Assert: request side
	require.NoError(t, err)
	require.Equal(t, "function.functions.create", authz.GotPermissionKey)
	got := ops.gotCreate
	require.Equal(t, testProject, got.ProjectID)
	require.Equal(t, testEnvID, got.EnvironmentID)
	require.Equal(t, "thumbs", got.Name)
	require.Equal(t, "thumbnailer", got.Settings.DisplayName)
	require.Equal(t, int32(4), got.Settings.Concurrency)
	require.Equal(t, int32(60), got.Settings.TimeoutSeconds)
	require.Equal(t, paasv1beta1.FunctionScaling{MinInstances: 1, MaxInstances: 8}, got.Settings.Scaling)
	require.True(t, resource.MustParse("512Mi").Equal(got.Settings.Resources.Limits[corev1.ResourceMemory]))
	require.Equal(t, paasv1beta1.FunctionAuthPublic, got.Settings.InvocationAuth)
	require.Equal(t, []paasv1beta1.FunctionSchedule{{Name: "nightly", Cron: "0 3 * * *", Method: "POST", Path: "/run"}}, got.Settings.Schedules)

	// Assert: response side
	out := resp
	require.Equal(t, testFunction, out.GetFunctionId())
	require.Equal(t, testProject, out.GetProjectId())
	require.Equal(t, testEnvID, out.GetEnvironmentId())
	require.Equal(t, "thumbs", out.GetName())
	require.Equal(t, "thumbnailer", out.GetSettings().GetDisplayName())
	require.Equal(t, int32(8), out.GetSettings().GetScaling().GetMaxInstances())
	require.Equal(t, "512Mi", out.GetSettings().GetResources().GetLimits().GetMemory())
	require.Equal(t, functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC, out.GetSettings().GetInvocationAuth())
	require.Equal(t, "nightly", out.GetSettings().GetSchedules()[0].GetName())
	require.Equal(t, testVersion, out.GetActiveVersionRef())
	require.Equal(t, "fnv-bbbbbbbbbb", out.GetCurrentVersionRef())
	require.Equal(t, "thumbs-abc123.apps.example.test", out.GetHostname())
	require.Equal(t, "VersionReady", out.GetConditions()[0].GetReason())
	require.Equal(t, int64(7000), out.GetCreateTime().GetSeconds())
}

func TestServer_CreateFunction_UnspecifiedAuthLeavesTheDefaultToTheService(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionRequest{
		ProjectId: testProject, Settings: &functionv1.FunctionSettings{DisplayName: "x"},
	})))

	// Assert: an empty value, not PUBLIC, so the service can apply IAM.
	require.NoError(t, err)
	require.Empty(t, ops.gotCreate.Settings.InvocationAuth)
}

func TestServer_CreateFunction_RejectsUnparsableQuantity(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionRequest{
		ProjectId: testProject,
		Settings:  &functionv1.FunctionSettings{Resources: &applicationv1.ResourceRequirements{Requests: &applicationv1.ResourceQuantities{Cpu: "lots"}}},
	})))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_ListFunctions_TranslatesPagingAndItems(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fns: []paasv1beta1.Function{*sampleFunction()}, next: "tok-2"}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListFunctions(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.ListFunctionsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, PageSize: 10, PageToken: "tok-1", Name: "thumbs",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [5]any{testProject, testEnvID, "thumbs", 10, "tok-1"}, [5]any{ops.gotProject, ops.gotEnv, ops.gotName, ops.gotPageSize, ops.gotToken})
	require.Len(t, resp.GetFunctions(), 1)
	require.Equal(t, "tok-2", resp.GetNextPageToken())
}

func TestServer_UpdateFunction_TranslatesRequest(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.UpdateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.UpdateFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
		Resource:   &functionv1.Function{Etag: "7", Settings: &functionv1.FunctionSettings{DisplayName: "renamed"}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"settings.display_name"}},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testFunction, ops.gotUpdate.FunctionID)
	require.Equal(t, "renamed", ops.gotUpdate.Resource.GetSettings().GetDisplayName())
	require.Equal(t, "7", ops.gotUpdate.Resource.GetEtag())
	require.Equal(t, []string{"settings.display_name"}, ops.gotUpdate.UpdateMask.GetPaths())
}

func TestServer_DeleteFunction_ForwardsTheIDs(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.DeleteFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.DeleteFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [3]string{testProject, testEnvID, testFunction}, [3]string{ops.gotProject, ops.gotEnv, ops.gotFunctionID})
}

func TestServer_CreateFunctionVersion_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{version: sampleVersion()}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateFunctionVersion(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionVersionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction, BuildId: "bld-aaaaaaaaaa", EntryPoint: "handler", ConfigRef: "cfg-1",
		Container: &functionv1.FunctionContainer{Command: []string{"run"}, Args: []string{"--x"}, Env: []*applicationv1.EnvVar{{Name: "A", Value: "1"}}},
	})))

	// Assert
	require.NoError(t, err)
	in := ops.gotVersion
	require.Equal(t, [5]string{testProject, testEnvID, testFunction, "bld-aaaaaaaaaa", "handler"}, [5]string{in.ProjectID, in.EnvironmentID, in.FunctionID, in.BuildID, in.EntryPoint})
	require.Equal(t, "cfg-1", in.ConfigRef)
	require.Equal(t, paasv1beta1.FunctionContainerSpec{Command: []string{"run"}, Args: []string{"--x"}, Env: []paasv1beta1.EnvVar{{Name: "A", Value: "1"}}}, in.Container)
	out := resp
	require.Equal(t, testVersion, out.GetFunctionVersionId())
	require.Equal(t, testFunction, out.GetFunctionId())
	require.Equal(t, testProject, out.GetProjectId())
	require.Equal(t, testEnvID, out.GetEnvironmentId())
	require.Equal(t, "bld-aaaaaaaaaa", out.GetBuildId())
	require.Equal(t, "handler", out.GetEntryPoint())
	require.Equal(t, "cfg-1", out.GetConfigRef())
	require.Equal(t, []string{"run"}, out.GetContainer().GetCommand())
	require.Equal(t, "A", out.GetContainer().GetEnv()[0].GetName())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, out.GetStatus().GetPhase())
	require.Equal(t, int64(8000), out.GetCreateTime().GetSeconds())
}

func TestServer_ListFunctionVersions_TranslatesPagingAndItems(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{versions: []paasv1beta1.FunctionVersion{*sampleVersion()}, next: "tok-2"}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListFunctionVersions(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.ListFunctionVersionsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction, PageSize: 5, PageToken: "tok-1",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testFunction, ops.gotFunctionID)
	require.Equal(t, 5, ops.gotPageSize)
	require.Equal(t, "tok-1", ops.gotToken)
	require.Len(t, resp.GetVersions(), 1)
	require.Equal(t, "tok-2", resp.GetNextPageToken())
}

func TestServer_ActivateFunctionVersion_ForwardsTheIDsAndReturnsTheFunction(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ActivateFunctionVersion(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.ActivateFunctionVersionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction, FunctionVersionId: testVersion,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [2]string{testFunction, testVersion}, [2]string{ops.gotFunctionID, ops.gotVersionID})
	require.Equal(t, testFunction, resp.GetFunctionId())
}

func TestServer_GetFunction_ReportsTheDispatchersTriggerStatusesOfCurrentTriggersOnly(t *testing.T) {
	// Arrange
	fn := sampleFunction()
	fn.Spec.Triggers = []paasv1beta1.FunctionTrigger{
		{Name: "orders", Type: paasv1beta1.FunctionTriggerTypePubSub, Topic: "orders", Subscription: "orders-fn"},
		{Name: "audit", Type: paasv1beta1.FunctionTriggerTypePubSub, Topic: "audit", Subscription: "audit-fn"},
	}
	dropped := metav1.NewTime(time.Unix(9500, 0))
	fn.Status.Triggers = []paasv1beta1.FunctionTriggerStatus{
		{Name: "orders", State: paasv1beta1.FunctionTriggerSubscriptionNotFound, Message: "gone", LastTransitionTime: metav1.NewTime(time.Unix(9000, 0)), LastDroppedTime: &dropped},
		{Name: "removed", State: paasv1beta1.FunctionTriggerRunning, LastTransitionTime: metav1.NewTime(time.Unix(9000, 0))},
	}
	s := function.NewServer(&fakeFunctionOps{fn: fn}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.GetFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
	})))

	// Assert: the stale entry is dropped; a trigger nobody reported on yet has none.
	require.NoError(t, err)
	got := resp.GetTriggerStatuses()
	require.Len(t, got, 1)
	require.Equal(t, "orders", got[0].GetName())
	require.Equal(t, "SubscriptionNotFound", got[0].GetState())
	require.Equal(t, "gone", got[0].GetMessage())
	require.Equal(t, int64(9000), got[0].GetLastTransitionTime().GetSeconds())
	require.Equal(t, int64(9500), got[0].GetLastDroppedTime().GetSeconds())
}
