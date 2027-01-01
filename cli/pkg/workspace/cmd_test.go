package workspace_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"google.golang.org/grpc"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

const wsID = "ws-0123456789"

type server struct {
	workspacev1.UnimplementedWorkspaceServiceServer
	exec    *workspacev1.ExecCommandRequest
	written []byte
	code    int32
	started *workspacev1.StartExecRequest
	polls   int
	created *workspacev1.CreateWorkspaceRequest
}

func (s *server) CreateWorkspace(_ context.Context, req *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error) {
	s.created = req
	return &workspacev1.Workspace{WorkspaceId: wsID, Name: req.GetName()}, nil
}

type volumeServer struct {
	applicationv1.UnimplementedVolumeServiceServer
}

func (volumeServer) ListVolumes(context.Context, *applicationv1.ListVolumesRequest) (*applicationv1.ListVolumesResponse, error) {
	return &applicationv1.ListVolumesResponse{Volumes: []*applicationv1.Volume{{VolumeId: "vol-1", Name: "repo-data"}}}, nil
}

func (s *server) StartExec(_ context.Context, req *workspacev1.StartExecRequest) (*workspacev1.StartExecResponse, error) {
	s.started = req
	return &workspacev1.StartExecResponse{ExecId: "ex-0123456789ab"}, nil
}

// GetExec answers RUNNING with the first line, then EXITED with the rest.
func (s *server) GetExec(_ context.Context, req *workspacev1.GetExecRequest) (*workspacev1.GetExecResponse, error) {
	s.polls++
	if s.polls == 1 {
		return &workspacev1.GetExecResponse{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Running"}, Stdout: "one\n", StdoutNextOffset: 4}, nil
	}
	if req.GetStdoutOffset() != 4 {
		return nil, context.Canceled
	}
	return &workspacev1.GetExecResponse{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Exited"}, ExitCode: &s.code, Stdout: "two\n", StdoutNextOffset: 8}, nil
}

func (s *server) ExecCommand(_ context.Context, req *workspacev1.ExecCommandRequest) (*workspacev1.ExecCommandResponse, error) {
	s.exec = req
	return &workspacev1.ExecCommandResponse{ExitCode: &s.code, Stdout: "hello\n"}, nil
}

func (s *server) WriteFile(_ context.Context, req *workspacev1.WriteFileRequest) (*workspacev1.WriteFileResponse, error) {
	s.written = req.GetData()
	return &workspacev1.WriteFileResponse{Path: req.GetPath(), SizeBytes: int32(len(s.written))}, nil
}

func (s *server) ReadFile(context.Context, *workspacev1.ReadFileRequest) (*workspacev1.ReadFileResponse, error) {
	return &workspacev1.ReadFileResponse{Content: &workspacev1.ReadFileResponse_Text{Text: "content"}}, nil
}

func TestExecPassesTheArgumentsAndReportsAFailingCommand(t *testing.T) {
	srv := &server{}
	f, out := newTestFactory(t, srv)

	err := execCommand(t, f, out, "workspaces", "exec", wsID, "--project", "p", "--environment", "e", "--", "ls", "-l")

	require.NoError(t, err)
	assert.Equal(t, []string{"ls", "-l"}, srv.exec.GetCommand())
	assert.Equal(t, wsID, srv.exec.GetWorkspaceId())
	assert.Contains(t, out.String(), "hello")

	srv.code = 2
	err = execCommand(t, f, out, "workspaces", "exec", wsID, "--project", "p", "--environment", "e", "--", "false")
	require.ErrorContains(t, err, "status 2")
}

func TestWriteSendsStandardInputAndReadPrintsTheFile(t *testing.T) {
	srv := &server{}
	f, out := newTestFactory(t, srv)
	f.IOStreams.In = strings.NewReader("data")

	require.NoError(t, execCommand(t, f, out, "workspaces", "write", wsID, "a.txt", "--project", "p", "--environment", "e"))
	assert.Equal(t, "data", string(srv.written))

	out.Reset()
	require.NoError(t, execCommand(t, f, out, "workspaces", "read", wsID, "a.txt", "--project", "p", "--environment", "e"))
	assert.Equal(t, "content", out.String())
}

func TestExecOverTheSyncLimitRunsInTheBackgroundAndFollowsIt(t *testing.T) {
	srv := &server{}
	f, out := newTestFactory(t, srv)

	err := execCommand(t, f, out, "workspaces", "exec", wsID, "--project", "p", "--environment", "e", "--timeout", "10m", "--", "make", "test")

	require.NoError(t, err)
	assert.Equal(t, []string{"make", "test"}, srv.started.GetCommand())
	assert.EqualValues(t, 600, srv.started.GetTimeoutSeconds())
	assert.Equal(t, 2, srv.polls)
	assert.Contains(t, out.String(), "one\ntwo\n")
}

func TestCreateResolvesVolumeNamesAndSendsTheTaskID(t *testing.T) {
	srv := &server{}
	f, out := newTestFactory(t, srv, func(g *grpc.Server) { applicationv1.RegisterVolumeServiceServer(g, volumeServer{}) })

	err := execCommand(t, f, out, "workspaces", "create", "--project", "p", "--environment", "e",
		"--name", "w", "--image", "img", "--task-id", "0b7c1f0e-5a1d-4e0e-9a55-3f0f6f1d2c11",
		"--volume", "repo-data:/repo", "--volume", "repo-data:/work:/objects")

	require.NoError(t, err)
	require.Len(t, srv.created.GetVolumes(), 2)
	assert.Equal(t, "vol-1", srv.created.Volumes[0].GetVolumeId())
	assert.Equal(t, "/repo", srv.created.Volumes[0].GetMountPath())
	assert.Empty(t, srv.created.Volumes[0].GetSharedMountPath())
	assert.Equal(t, "/objects", srv.created.Volumes[1].GetSharedMountPath())
	assert.Equal(t, "0b7c1f0e-5a1d-4e0e-9a55-3f0f6f1d2c11", srv.created.GetTaskId())
}

func TestCreateRejectsAMalformedVolumeFlagBeforeCallingTheServer(t *testing.T) {
	srv := &server{}
	f, out := newTestFactory(t, srv)

	err := execCommand(t, f, out, "workspaces", "create", "--project", "p", "--environment", "e",
		"--name", "w", "--image", "img", "--volume", "repo-data")

	require.ErrorContains(t, err, "--volume")
	assert.Nil(t, srv.created)
}

func TestCreateSendsTheApplicationsAndPortsToReach(t *testing.T) {
	// Arrange
	srv := &server{}
	f, out := newTestFactory(t, srv)

	// Act
	err := execCommand(t, f, out, "workspaces", "create", "--project", "p", "--environment", "e",
		"--name", "w", "--image", "img", "--application", "postgres:5432", "--application", "proxy:3128,8080")

	// Assert
	require.NoError(t, err)
	require.Len(t, srv.created.GetApplicationAccess(), 2)
	assert.Equal(t, "postgres", srv.created.ApplicationAccess[0].GetApplication())
	assert.Equal(t, []int32{5432}, srv.created.ApplicationAccess[0].GetPorts())
	assert.Equal(t, []int32{3128, 8080}, srv.created.ApplicationAccess[1].GetPorts())
	assert.Equal(t, workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_UNSPECIFIED, srv.created.GetNetwork(), "network is separate")
}

func TestCreateRejectsAMalformedApplicationFlagBeforeCallingTheServer(t *testing.T) {
	for _, bad := range []string{"postgres", "postgres:", ":5432", "postgres:abc", "postgres:5432,"} {
		t.Run(bad, func(t *testing.T) {
			// Arrange
			srv := &server{}
			f, out := newTestFactory(t, srv)

			// Act
			err := execCommand(t, f, out, "workspaces", "create", "--project", "p", "--environment", "e",
				"--name", "w", "--image", "img", "--application", bad)

			// Assert
			require.ErrorContains(t, err, "--application")
			assert.Nil(t, srv.created)
		})
	}
}
