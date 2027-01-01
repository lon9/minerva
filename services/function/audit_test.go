package function_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/services/function"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

type captureRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureRecorder) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func newAuditedServer(ops *fakeFunctionOps, authz *authztest.FakePermissionChecker) (*function.Server, *captureRecorder) {
	rec := &captureRecorder{}
	return function.NewServer(ops, authz, function.WithAuditRecorder(rec)), rec
}

func metadataOf(t *testing.T, e auditlog.Event) map[string]any {
	t.Helper()
	var meta map[string]any
	require.NoError(t, json.Unmarshal([]byte(e.Metadata), &meta))
	return meta
}

func TestServer_CreateFunction_RecordsAnAuditEventWithTheInvocationAuth(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, Name: "thumbs", Settings: &functionv1.FunctionSettings{DisplayName: "thumbnailer"},
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "function.functions.create", e.Action)
	require.Equal(t, "function", e.ResourceType)
	require.Equal(t, testFunction, e.ResourceID)
	require.Equal(t, testProject, e.ProjectID)
	require.Equal(t, "user-1", e.ActorID)
	require.Equal(t, auditlog.ActorUser, e.ActorType)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	meta := metadataOf(t, e)
	require.Equal(t, testEnvID, meta["environment_id"])
	require.Equal(t, "thumbnailer", meta["display_name"])
	require.Equal(t, "Public", meta["invocation_auth"], "who may call the endpoint is the change worth auditing")
}

func TestServer_UpdateFunction_RecordsTheInvocationAuthItSet(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.UpdateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.UpdateFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
		Resource:   &functionv1.Function{Settings: &functionv1.FunctionSettings{InvocationAuth: functionv1.FunctionAuth_FUNCTION_AUTH_PUBLIC}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"settings.invocation_auth"}},
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.Equal(t, "function.functions.update", rec.events[0].Action)
	require.Equal(t, testFunction, rec.events[0].ResourceID)
	require.Equal(t, "Public", metadataOf(t, rec.events[0])["invocation_auth"])
}

func TestServer_DeleteFunction_RecordsAnAuditEvent(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.DeleteFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.DeleteFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.Equal(t, "function.functions.delete", rec.events[0].Action)
	require.Equal(t, testFunction, rec.events[0].ResourceID)
	require.Equal(t, testEnvID, metadataOf(t, rec.events[0])["environment_id"])
}

func TestServer_CreateFunctionVersion_RecordsAnAuditEventOnTheVersion(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{version: sampleVersion()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateFunctionVersion(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionVersionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction, BuildId: "bld-aaaaaaaaaa",
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "function.versions.create", e.Action)
	require.Equal(t, "function_version", e.ResourceType)
	require.Equal(t, testVersion, e.ResourceID)
	meta := metadataOf(t, e)
	require.Equal(t, testFunction, meta["function_id"])
	require.Equal(t, "bld-aaaaaaaaaa", meta["build_id"])
}

func TestServer_ActivateFunctionVersion_RecordsAnAuditEventOnTheFunction(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.ActivateFunctionVersion(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.ActivateFunctionVersionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction, FunctionVersionId: testVersion,
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "function.versions.activate", e.Action)
	require.Equal(t, "function", e.ResourceType)
	require.Equal(t, testFunction, e.ResourceID)
	require.Equal(t, testVersion, metadataOf(t, e)["function_version_id"])
}

func TestServer_DeployFunction_RecordsAnAuditEventWithTheBuild(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{deploy: function.DeployResult{BuildID: "bld-aaaaaaaaaa"}}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.DeployFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.DeployFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "function.functions.deploy", e.Action)
	require.Equal(t, testFunction, e.ResourceID)
	require.Equal(t, "bld-aaaaaaaaaa", metadataOf(t, e)["build_id"])
}

func TestServer_DeployFunction_InlineSourceIsAuditedByDigestAndNeverByContent(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{deploy: function.DeployResult{BuildID: "bld-aaaaaaaaaa"}}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())
	// The digest covers path and content, in path order, whatever order the request used.
	sum := func(content string) string { h := sha256.Sum256([]byte(content)); return hex.EncodeToString(h[:]) }
	tree := sha256.Sum256([]byte("index.js\x00" + sum("SECRET_TOKEN=abc") + "\n" + "lib/util.js\x00" + sum("module.exports = {}") + "\n"))

	// Act
	_, err := s.DeployFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.DeployFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_Inline{Inline: &buildv1.InlineSource{Files: []*buildv1.InlineFile{
			{Path: "lib/util.js", Content: "module.exports = {}"},
			{Path: "index.js", Content: "SECRET_TOKEN=abc"},
		}}}},
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	meta := metadataOf(t, rec.events[0])
	require.Equal(t, "Inline", meta["source_type"])
	require.Equal(t, "2", meta["source_files"])
	require.Equal(t, "35", meta["source_bytes"])
	require.Equal(t, hex.EncodeToString(tree[:]), meta["source_sha256"])
	require.NotContains(t, rec.events[0].Metadata, "SECRET_TOKEN", "the source text must not reach the audit log")
	require.NotContains(t, rec.events[0].Metadata, "module.exports")
}

func TestServer_DeployFunction_GitSourceRecordsOnlyItsType(t *testing.T) {
	ops := &fakeFunctionOps{deploy: function.DeployResult{BuildID: "bld-aaaaaaaaaa"}}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.DeployFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.DeployFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
		Source: &buildv1.BuildSource{Source: &buildv1.BuildSource_Git{Git: &buildv1.GitSource{Url: "https://git.test/r.git"}}},
	})))

	require.NoError(t, err)
	meta := metadataOf(t, rec.events[0])
	require.Equal(t, "Git", meta["source_type"])
	require.NotContains(t, meta, "source_sha256")
}

func TestServer_DoesNotRecordAnAuditEventForDeniedOrFailedOperations(t *testing.T) {
	// Arrange
	deniedServer, deniedRec := newAuditedServer(&fakeFunctionOps{fn: sampleFunction()}, authztest.NewDenyAllPermissionChecker())
	failingServer, failingRec := newAuditedServer(&fakeFunctionOps{err: errors.New("boom")}, authztest.NewAllowAllPermissionChecker())
	req := func() *functionv1.DeleteFunctionRequest {
		return withCaller(&functionv1.DeleteFunctionRequest{ProjectId: testProject, FunctionId: testFunction})
	}

	// Act
	_, deniedErr := deniedServer.DeleteFunction(connecttest.WithRequest(t, context.Background(), req()))
	_, failedErr := failingServer.DeleteFunction(connecttest.WithRequest(t, context.Background(), req()))

	// Assert
	require.Error(t, deniedErr)
	require.Error(t, failedErr)
	require.Empty(t, deniedRec.events)
	require.Empty(t, failingRec.events)
}

func TestServer_ReadsAreNotAudited(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: sampleFunction(), version: sampleVersion()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	// Act
	_, errGet := s.GetFunction(connecttest.WithRequest(t, ctx, withCaller(&functionv1.GetFunctionRequest{ProjectId: testProject})))
	_, errList := s.ListFunctions(connecttest.WithRequest(t, ctx, withCaller(&functionv1.ListFunctionsRequest{ProjectId: testProject})))
	_, errGetVersion := s.GetFunctionVersion(connecttest.WithRequest(t, ctx, withCaller(&functionv1.GetFunctionVersionRequest{ProjectId: testProject})))
	_, errListVersions := s.ListFunctionVersions(connecttest.WithRequest(t, ctx, withCaller(&functionv1.ListFunctionVersionsRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, errGet)
	require.NoError(t, errList)
	require.NoError(t, errGetVersion)
	require.NoError(t, errListVersions)
	require.Empty(t, rec.events)
}

func TestServer_AuditedLongFieldsAreTruncated(t *testing.T) {
	// Arrange: the writer refuses metadata over 16 KiB and never resends it.
	fn := sampleFunction()
	fn.Spec.DisplayName = strings.Repeat("x", 5000)
	s, rec := newAuditedServer(&fakeFunctionOps{fn: fn}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateFunction(connecttest.WithRequest(t, context.Background(), withCaller(&functionv1.CreateFunctionRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.Less(t, len(rec.events[0].Metadata), 1024)
}
