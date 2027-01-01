package mcpadapter

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/pkg/mcpaccess"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
)

func TestRegisterAll_exposesManifestTools(t *testing.T) {
	tools := listRegisteredTools(t)

	assertWriteTool(t, tools, "manifest_plan_manifest")
	assertDestructiveTool(t, tools, "manifest_apply_manifest")
}

// manifest-admin forwards the MCP client's own token, and a service only admits
// such a token on an RPC that is itself a tool: an RPC missing here would make
// apply fail half way.
func TestEveryRPCApplyCallsIsAnMCPTool(t *testing.T) {
	for _, procedure := range []string{
		"project.v1.ProjectService/ListProjects", "project.v1.ProjectService/ListEnvironments",
		"project.v1.ProjectService/CreateEnvironment", "project.v1.ProjectService/UpdateEnvironment",
		"project.v1.ProjectService/ListAvailableServices", "project.v1.ProjectService/ListEnabledServices",
		"application.v1.ApplicationService/ListApplications", "application.v1.ApplicationService/CreateApplication",
		"application.v1.ApplicationService/UpdateApplication", "application.v1.JobService/ListJobs",
		"application.v1.JobService/CreateJob", "application.v1.JobService/UpdateJob",
		"application.v1.VolumeService/ListVolumes", "application.v1.VolumeService/CreateVolume",
		"application.v1.VolumeService/UpdateVolume",
		"function.v1.FunctionService/ListFunctions", "function.v1.FunctionService/CreateFunction", "function.v1.FunctionService/UpdateFunction",
		"database.v1.DatabaseService/ListDatabases", "database.v1.DatabaseService/CreateDatabase", "database.v1.DatabaseService/UpdateDatabase",
		"kv.v1.KVService/ListKVStores", "kv.v1.KVService/CreateKVStore", "kv.v1.KVService/UpdateKVStore",
		"pubsub.v1.PubSubService/ListTopics", "pubsub.v1.PubSubService/CreateTopic", "pubsub.v1.PubSubService/UpdateTopic",
		"pubsub.v1.PubSubService/ListSubscriptions", "pubsub.v1.PubSubService/CreateSubscription", "pubsub.v1.PubSubService/UpdateSubscription",
		"storage.v1.StorageService/ListBuckets", "storage.v1.StorageService/CreateBucket", "storage.v1.StorageService/UpdateBucket",
		"routing.v1.RoutingService/ListCustomDomains", "routing.v1.RoutingService/CreateCustomDomain", "routing.v1.RoutingService/UpdateCustomDomain",
		"config.v1.ConfigService/ListConfigRevisions", "config.v1.ConfigService/CreateConfigRevision",
		"secret.v1.SecretService/ListSecrets", "secret.v1.SecretService/CreateSecret", "secret.v1.SecretService/UpdateSecret",
		"secret.v1.SecretService/ListSecretVersions",
		"build.v1.BuildService/ListBuilds", "build.v1.BuildService/GetBuild", "build.v1.BuildService/TriggerBuild",
		"release.v1.ReleaseService/ListReleases", "release.v1.ReleaseService/CreateRelease",
	} {
		assert.True(t, mcpaccess.Allows("/paas."+procedure, []string{mcpaccess.ScopeWrite}), "%s is not an MCP tool", procedure)
	}
}

// streamConn answers one server-streaming call with messages, then err.
type streamConn struct {
	stubConn
	messages []*manifestv1.ApplyManifestResponse
	err      error
	sent     *manifestv1.ApplyManifestRequest
}

func (c *streamConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return &fakeStream{conn: c}, nil
}

type fakeStream struct {
	grpc.ClientStream
	conn *streamConn
	next int
}

func (s *fakeStream) SendMsg(m any) error {
	b, err := proto.Marshal(m.(proto.Message))
	if err != nil {
		return err
	}
	s.conn.sent = &manifestv1.ApplyManifestRequest{}
	return proto.Unmarshal(b, s.conn.sent)
}

func (s *fakeStream) CloseSend() error { return nil }

func (s *fakeStream) RecvMsg(m any) error {
	if s.next >= len(s.conn.messages) {
		if s.conn.err != nil {
			return s.conn.err
		}
		return io.EOF
	}
	b, err := proto.Marshal(s.conn.messages[s.next])
	s.next++
	if err != nil {
		return err
	}
	return proto.Unmarshal(b, m.(proto.Message))
}

func callApply(t *testing.T, cc grpc.ClientConnInterface) *mcp.CallToolResult {
	t.Helper()
	ctx := context.Background()
	server := mcp.NewServer(&mcp.Implementation{Name: "test-mcp-adapter", Version: "0.0.1"}, nil)
	require.NoError(t, RegisterAll(server, cc, 0))
	ct, st := mcp.NewInMemoryTransports()
	_, err := server.Connect(ctx, st, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmation": "p1"}}, nil
		},
	})
	cs, err := client.Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { cs.Close() })
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "manifest_apply_manifest",
		Arguments: map[string]any{"project_id": "p1", "manifest": "m", "plan_hash": "h"}})
	require.NoError(t, err)
	return res
}

func streamedKeys(t *testing.T, res *mcp.CallToolResult) []string {
	t.Helper()
	var out struct {
		Messages []map[string]any `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &out))
	var keys []string
	for _, m := range out.Messages {
		for k := range m {
			keys = append(keys, k)
		}
	}
	return keys
}

func TestApplyManifestTool_returnsEveryStreamedMessageExceptHeartbeats(t *testing.T) {
	beat := &manifestv1.ApplyManifestResponse{Event: &manifestv1.ApplyManifestResponse_Heartbeat{Heartbeat: &manifestv1.ApplyHeartbeat{}}}
	conn := &streamConn{messages: []*manifestv1.ApplyManifestResponse{
		beat,
		{Event: &manifestv1.ApplyManifestResponse_Result{Result: &manifestv1.ResourceResult{Name: "orders"}}},
		beat,
		{Event: &manifestv1.ApplyManifestResponse_Finished{Finished: &manifestv1.ApplyFinished{Converged: true}}},
	}}

	res := callApply(t, conn)

	assert.False(t, res.IsError)
	assert.Equal(t, "h", conn.sent.GetPlanHash())
	assert.Equal(t, []string{"result", "finished"}, streamedKeys(t, res))
}

// What was already written must still be reported when the stream breaks.
func TestApplyManifestTool_keepsWhatArrivedWhenTheStreamFails(t *testing.T) {
	conn := &streamConn{
		messages: []*manifestv1.ApplyManifestResponse{{Event: &manifestv1.ApplyManifestResponse_Result{Result: &manifestv1.ResourceResult{Name: "orders"}}}},
		err:      status.Error(codes.Unavailable, "connection reset"),
	}

	res := callApply(t, conn)

	assert.True(t, res.IsError)
	require.Len(t, res.Content, 2)
	assert.Contains(t, res.Content[1].(*mcp.TextContent).Text, "orders")
}
