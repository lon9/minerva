package workspace_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	"github.com/lon9/minerva/sdk/go/workspace"
)

type server struct {
	workspacev1.UnimplementedWorkspaceServiceServer
	creates, execs, gets int
	file                 []byte
	// left is how long each call that runs in the Pod had until its deadline.
	left []time.Duration
}

func (s *server) record(ctx context.Context) {
	d, _ := ctx.Deadline()
	s.left = append(s.left, time.Until(d))
}

func (s *server) CreateWorkspace(context.Context, *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error) {
	s.creates++
	if s.creates == 1 {
		return nil, status.Error(codes.Unavailable, "namespace not ready")
	}
	return &workspacev1.Workspace{WorkspaceId: "w"}, nil
}

func (s *server) GetWorkspace(context.Context, *workspacev1.GetWorkspaceRequest) (*workspacev1.Workspace, error) {
	s.gets++
	phase := commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS
	if s.gets > 1 {
		phase = commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE
	}
	return &workspacev1.Workspace{Status: &commonv1.ResourceStatus{Phase: phase, Reason: "Provisioning"}}, nil
}

func (s *server) ExecCommand(ctx context.Context, _ *workspacev1.ExecCommandRequest) (*workspacev1.ExecCommandResponse, error) {
	s.record(ctx)
	s.execs++
	return nil, status.Error(codes.Unavailable, "gone")
}

func (s *server) GetExec(ctx context.Context, _ *workspacev1.GetExecRequest) (*workspacev1.GetExecResponse, error) {
	s.record(ctx)
	return &workspacev1.GetExecResponse{}, nil
}

func (s *server) ReadFile(ctx context.Context, _ *workspacev1.ReadFileRequest) (*workspacev1.ReadFileResponse, error) {
	s.record(ctx)
	return &workspacev1.ReadFileResponse{Content: &workspacev1.ReadFileResponse_Data{Data: s.file}}, nil
}

func newClient(t *testing.T, srv workspacev1.WorkspaceServiceServer) *workspace.Client {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	workspacev1.RegisterWorkspaceServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return workspace.NewClient(conn, workspace.WithCreateRetry(3, time.Millisecond))
}

func TestClient(t *testing.T) {
	ctx := context.Background()
	srv := &server{file: make([]byte, 4<<20)}
	c := newClient(t, srv)

	ws, err := c.CreateWorkspace(ctx, &workspacev1.CreateWorkspaceRequest{})
	require.NoError(t, err, "create retries while the Namespace is not there")
	assert.Equal(t, "w", ws.GetWorkspaceId())

	got, err := c.WaitWorkspace(ctx, "p", "e", "w", time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, got.GetStatus().GetPhase())

	_, err = c.ExecCommand(ctx, &workspacev1.ExecCommandRequest{})
	require.Error(t, err)
	assert.Equal(t, 1, srv.execs, "a command is never sent twice")

	file, err := c.ReadFile(ctx, &workspacev1.ReadFileRequest{})
	require.NoError(t, err, "the largest file is over gRPC's default limit with its envelope")
	assert.Len(t, file.GetData(), 4<<20)
}

// A command may run for up to 45 s, longer than the 30 s a call gets by default.
func TestDeadlineFollowsTheCommandLimit(t *testing.T) {
	srv := &server{}
	c := newClient(t, srv)

	_, _ = c.ExecCommand(context.Background(), &workspacev1.ExecCommandRequest{TimeoutSeconds: 45})
	_, _ = c.ExecCommand(context.Background(), &workspacev1.ExecCommandRequest{})
	_, _ = c.ReadFile(context.Background(), &workspacev1.ReadFileRequest{})
	own, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = c.ExecCommand(own, &workspacev1.ExecCommandRequest{TimeoutSeconds: 45})

	require.Len(t, srv.left, 4)
	for i, want := range []time.Duration{60 * time.Second, 45 * time.Second, 60 * time.Second, 5 * time.Second} {
		assert.InDelta(t, want.Seconds(), srv.left[i].Seconds(), 2, "call %d", i)
	}
}

// GetExec may wait up to wait_seconds, so its deadline is that plus a margin.
func TestGetExecDeadlineFollowsItsWait(t *testing.T) {
	srv := &server{}
	c := newClient(t, srv)

	_, _ = c.GetExec(context.Background(), &workspacev1.GetExecRequest{WaitSeconds: 30})
	_, _ = c.GetExec(context.Background(), &workspacev1.GetExecRequest{})

	require.Len(t, srv.left, 2)
	for i, want := range []time.Duration{45 * time.Second, 15 * time.Second} {
		assert.InDelta(t, want.Seconds(), srv.left[i].Seconds(), 2, "call %d", i)
	}
}
