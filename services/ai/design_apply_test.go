package ai_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/llm"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/ai"
)

// fakeProjectService stands in for the Project Service behind mcp-adapter.
type fakeProjectService struct {
	projectv1.UnimplementedProjectServiceServer
	environments []*projectv1.Environment
}

func (f *fakeProjectService) ListEnvironments(context.Context, *projectv1.ListEnvironmentsRequest) (*projectv1.ListEnvironmentsResponse, error) {
	return &projectv1.ListEnvironmentsResponse{Environments: f.environments}, nil
}

// startDesignTools runs the real tenant tool registration, backed by fake services.
func startDesignTools(t *testing.T, projects *fakeProjectService) realConnector {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	grpcSrv := grpc.NewServer()
	projectv1.RegisterProjectServiceServer(grpcSrv, projects)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return realConnector{conn: conn, tokens: new([]string)}
}

// recordingExecutor records writes instead of performing them.
type recordingExecutor struct{ created []proto.Message }

func (e *recordingExecutor) Create(_ context.Context, req proto.Message) error {
	e.created = append(e.created, req)
	return nil
}
func (e *recordingExecutor) Update(context.Context, proto.Message) error { return nil }
func (e *recordingExecutor) Delete(context.Context, manifest.Resolved, proto.Message) error {
	return nil
}

// TestDesignArchitecture_DesignToPlanToApply drives the whole path with only the
// model scripted: the model reads the project through the real mcp-adapter tools
// and the local validate tool, DesignArchitecture re-validates its final manifest,
// and that same manifest then applies through manifest.Apply and creates exactly
// what the plan announced.
func TestDesignArchitecture_DesignToPlanToApply(t *testing.T) {
	// Arrange
	a := newAnalyzeFixture(t, []string{ai.PermissionUse})
	a.projects.orgs[checkProject] = a.org
	a.project = checkProject
	a.seedCredential(t)
	connector := startDesignTools(t, &fakeProjectService{
		environments: []*projectv1.Environment{{EnvironmentId: checkEnv, Name: "prod"}},
	})
	checker, backends := newChecker()
	designer := ai.NewDesigner(ai.DesignerDeps{
		LLM: a.factory, Connector: connector,
		Runs:  ai.NewRunRecorder(a.runs, auditlog.Discard, nil),
		Usage: a.usage, Validator: checker,
	})
	core := ai.NewCredentialCore(a.store, a.keyring, testPolicy(), a.verify)
	a.srv = ai.NewConnectServer(core, a.checker, fakeRoles{}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		ai.WithProjectOrganizations(a.projects), ai.WithDesigner(designer), ai.WithRuns(a.results, a.runs))
	manifestJSON, err := json.Marshal(validBucketManifest)
	require.NoError(t, err)
	answer := `{"summary":"One bucket.","design_notes":[],"unsupported":["GPU nodes"],"assumptions":["private bucket"]}` +
		"\n```yaml\n" + validBucketManifest + "\n```"
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "1", Name: "project_list_environments", Arguments: json.RawMessage(`{"project_id":"` + checkProject + `"}`)}}},
		{ToolCalls: []llm.ToolCall{{ID: "2", Name: ai.ToolValidateManifest, Arguments: json.RawMessage(`{"manifest_yaml":` + string(manifestJSON) + `}`)}}},
		{Text: answer},
	}

	// Act
	resp, err := a.design(t, a.designRequest(), "user-token")

	// Assert: the design
	require.NoError(t, err)
	require.True(t, resp.GetValid(), "errors: %v", resp.GetErrors())
	require.Equal(t, []string{"GPU nodes"}, resp.GetUnsupported())
	require.Len(t, resp.GetPlan(), 1)
	require.Equal(t, "user-token", backends.token, "reads use the caller's own token")
	var sawEnvironment bool
	for _, m := range a.llm.requests[1].Messages {
		if m.Role == llm.RoleTool && strings.Contains(m.Text, "prod") {
			sawEnvironment = true
		}
	}
	require.True(t, sawEnvironment, "the real adapter tool result reaches the model")

	// Act: apply the returned manifest, as `minerva apply -f -` does
	resources, err := manifest.Parse(strings.NewReader(resp.GetManifestYaml()))
	require.NoError(t, err)
	resolved, err := manifest.Resolve(context.Background(), fakeLookup{}, resources, manifest.Scope{Project: checkProject})
	require.NoError(t, err)
	exec := &recordingExecutor{}
	result, err := manifest.Apply(context.Background(), backends.finder, exec, resolved, manifest.ApplyOptions{})

	// Assert: the apply
	require.NoError(t, err)
	require.Len(t, result.Outcomes, 1)
	require.Equal(t, manifest.StatusCreated, result.Outcomes[0].Status)
	require.Len(t, exec.created, 1)
	created, ok := exec.created[0].(*storagev1.CreateBucketRequest)
	require.True(t, ok, "got %T", exec.created[0])
	require.Equal(t, resp.GetPlan()[0].GetName(), created.GetName(), "apply creates what the plan announced")
}
