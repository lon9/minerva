package ai_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"

	// Blank import: the adapter publishes tools for the generated protos linked
	// into the binary, and cmd/mcp-adapter links them all through the SDK.
	_ "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/services/ai"
	"github.com/lon9/minerva/services/ai/mcpclient"
	mcpadapter "github.com/lon9/minerva/services/mcp-adapter"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

const crashLogLine = "./main.go:12:2: undefined: handler.New"

// fakeBuildService stands in for the Build Service behind mcp-adapter.
type fakeBuildService struct {
	buildv1.UnimplementedBuildServiceServer
	logs string
}

func (f *fakeBuildService) GetBuildLogs(context.Context, *buildv1.GetBuildLogsRequest) (*buildv1.GetBuildLogsResponse, error) {
	return &buildv1.GetBuildLogsResponse{Content: f.logs}, nil
}

// realConnector runs the real tool registration (Tenant audience) in process,
// as cmd/ai-admin does, backed by a gRPC connection to a fake Build Service. It
// records the token each connection was opened for.
type realConnector struct {
	conn   *grpc.ClientConn
	tokens *[]string
}

func (c realConnector) Connect(ctx context.Context, token string, allow []string) (ai.ToolSession, error) {
	*c.tokens = append(*c.tokens, token)
	server := mcp.NewServer(&mcp.Implementation{Name: "tools-under-test", Version: "0"}, nil)
	if err := mcpadapter.RegisterAll(server, c.conn, protomcp.AudienceTenant); err != nil {
		return nil, err
	}
	return mcpclient.Connect(ctx, mcpclient.Config{Server: server, Allow: allow})
}

func startBuildService(t *testing.T, build *fakeBuildService) realConnector {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	grpcSrv := grpc.NewServer()
	buildv1.RegisterBuildServiceServer(grpcSrv, build)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return realConnector{conn: conn, tokens: new([]string)}
}

// TestAnalyzeFailure_ThroughRealMCPAdapter drives AnalyzeFailure end to end
// through the real tool registration and the real MCP client: the scripted
// model asks for the build log, the call reaches the (fake) Build Service, and
// the evidence in the answer is grounded in what came back.
func TestAnalyzeFailure_ThroughRealMCPAdapter(t *testing.T) {
	// Arrange
	a := newAnalyzeFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	connector := startBuildService(t, &fakeBuildService{logs: "Step 4/7 : RUN go build ./...\n" + crashLogLine + "\n"})
	analyzer := ai.NewAnalyzer(ai.AnalyzerDeps{
		LLM: a.factory, Connector: connector,
		Runs: ai.NewRunRecorder(a.runs, auditlog.Discard, nil), Usage: a.usage,
	})
	core := ai.NewCredentialCore(a.store, a.keyring, testPolicy(), a.verify)
	a.srv = ai.NewConnectServer(core, a.checker, fakeRoles{}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		ai.WithProjectOrganizations(a.projects), ai.WithAnalyzer(analyzer), ai.WithRuns(a.results, a.runs))

	req := a.releaseTarget()
	req.Target = &aiv1.AnalyzeFailureRequest_BuildId{BuildId: req.GetEnvironmentId()}
	a.llm.responses = []*llm.Response{
		{ToolCalls: []llm.ToolCall{{ID: "c1", Name: "build_get_build_logs", Arguments: json.RawMessage(
			`{"project_id":"` + req.GetProjectId() + `","environment_id":"` + req.GetEnvironmentId() + `","build_id":"` + req.GetEnvironmentId() + `"}`)}}},
		{Text: `{"summary":"Compile error.","probable_cause":"handler.New is undefined.",` +
			`"evidence":[{"source":"build_get_build_logs","excerpt":"` + crashLogLine + `"},{"source":"build_get_build_logs","excerpt":"invented line"}],` +
			`"suggestions":["Define handler.New."]}`},
	}

	// Act
	resp, err := a.analyze(t, req, "user-token")

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetEvidence(), 1, "the invented excerpt must be dropped")
	require.Equal(t, crashLogLine, resp.GetEvidence()[0].GetExcerpt())
	require.Equal(t, []string{"user-token"}, *connector.tokens, "the tools must run as the caller")
	tools := map[string]bool{}
	for _, r := range a.llm.requests {
		for _, td := range r.Tools {
			tools[td.Name] = true
		}
	}
	for name := range tools {
		require.Contains(t, ai.AnalyzeFailureTools, name, "only allowlisted tools may be offered to the model")
	}
}
