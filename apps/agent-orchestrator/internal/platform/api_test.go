package platform

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	paas "github.com/lon9/minerva/sdk/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeVolumes struct {
	applicationv1.UnimplementedVolumeServiceServer
	got *applicationv1.ListVolumesRequest
}

func (f *fakeVolumes) ListVolumes(_ context.Context, r *applicationv1.ListVolumesRequest) (*applicationv1.ListVolumesResponse, error) {
	f.got = r
	return &applicationv1.ListVolumesResponse{Volumes: []*applicationv1.Volume{{Name: "repo", VolumeId: "v1"}}}, nil
}

type fakeTasks struct {
	projectv1.UnimplementedProjectServiceServer
	created, closed string
}

func (f *fakeTasks) CreateTask(_ context.Context, r *projectv1.CreateTaskRequest) (*projectv1.Task, error) {
	f.created = r.GetProjectId()
	return &projectv1.Task{TaskId: "t1"}, nil
}

func (f *fakeTasks) CloseTask(_ context.Context, r *projectv1.CloseTaskRequest) (*projectv1.Task, error) {
	f.closed = r.GetTaskId()
	return &projectv1.Task{TaskId: r.GetTaskId()}, nil
}

// target is what every call on one Workspace has to name.
type target interface {
	GetProjectId() string
	GetEnvironmentId() string
	GetWorkspaceId() string
}

type fakeWorkspaces struct {
	workspacev1.UnimplementedWorkspaceServiceServer
	targets []string
	err     error
	exit    int32
	execs   []*workspacev1.ExecCommandRequest
	starts  []*workspacev1.StartExecRequest
	gets    []*workspacev1.GetExecRequest
	writes  []*workspacev1.WriteFileRequest
	read    string
}

func (f *fakeWorkspaces) saw(r target) {
	f.targets = append(f.targets, r.GetProjectId()+"/"+r.GetEnvironmentId()+"/"+r.GetWorkspaceId())
}

func (f *fakeWorkspaces) CreateWorkspace(_ context.Context, r *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error) {
	return &workspacev1.Workspace{WorkspaceId: "w1", Name: r.GetName()}, f.err
}

func (f *fakeWorkspaces) GetWorkspace(_ context.Context, r *workspacev1.GetWorkspaceRequest) (*workspacev1.Workspace, error) {
	f.saw(r)
	return &workspacev1.Workspace{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}}, f.err
}

func (f *fakeWorkspaces) DeleteWorkspace(_ context.Context, r *workspacev1.DeleteWorkspaceRequest) (*workspacev1.DeleteWorkspaceResponse, error) {
	f.saw(r)
	return &workspacev1.DeleteWorkspaceResponse{}, f.err
}

func (f *fakeWorkspaces) ExecCommand(_ context.Context, r *workspacev1.ExecCommandRequest) (*workspacev1.ExecCommandResponse, error) {
	f.saw(r)
	f.execs = append(f.execs, r)
	return &workspacev1.ExecCommandResponse{ExitCode: &f.exit, Stderr: "fatal: no"}, f.err
}

func (f *fakeWorkspaces) StartExec(_ context.Context, r *workspacev1.StartExecRequest) (*workspacev1.StartExecResponse, error) {
	f.saw(r)
	f.starts = append(f.starts, r)
	return &workspacev1.StartExecResponse{ExecId: "e1"}, f.err
}

func (f *fakeWorkspaces) GetExec(_ context.Context, r *workspacev1.GetExecRequest) (*workspacev1.GetExecResponse, error) {
	f.saw(r)
	f.gets = append(f.gets, r)
	return &workspacev1.GetExecResponse{}, f.err
}

func (f *fakeWorkspaces) ReadFile(_ context.Context, r *workspacev1.ReadFileRequest) (*workspacev1.ReadFileResponse, error) {
	f.saw(r)
	f.read = r.GetPath()
	return &workspacev1.ReadFileResponse{Content: &workspacev1.ReadFileResponse_Text{Text: "hi"}}, f.err
}

func (f *fakeWorkspaces) WriteFile(_ context.Context, r *workspacev1.WriteFileRequest) (*workspacev1.WriteFileResponse, error) {
	f.saw(r)
	f.writes = append(f.writes, r)
	return &workspacev1.WriteFileResponse{}, f.err
}

// newTestAPI serves the fakes on loopback and returns the API of Project p, Environment e.
func newTestAPI(t *testing.T, volumes *fakeVolumes, tasks *fakeTasks, workspaces *fakeWorkspaces) *API {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	applicationv1.RegisterVolumeServiceServer(server, volumes)
	projectv1.RegisterProjectServiceServer(server, tasks)
	workspacev1.RegisterWorkspaceServiceServer(server, workspaces)
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)

	client, err := paas.NewClient(context.Background(),
		paas.WithEndpoint(lis.Addr().String()), paas.WithStaticToken("token"))
	if err != nil {
		t.Fatal(err)
	}
	api := &API{client: client, projectID: "p", environmentID: "e"}
	t.Cleanup(func() { _ = api.Close() })
	return api
}

func TestAPIFindsTheVolumeOfItsEnvironment(t *testing.T) {
	volumes := &fakeVolumes{}
	api := newTestAPI(t, volumes, &fakeTasks{}, &fakeWorkspaces{})

	id, err := api.VolumeID(context.Background(), "repo")

	if err != nil || id != "v1" {
		t.Fatalf("id, err = %q, %v", id, err)
	}
	if volumes.got.GetProjectId() != "p" || volumes.got.GetEnvironmentId() != "e" {
		t.Errorf("request = %v", volumes.got)
	}
}

func TestAPICreatesAndClosesATask(t *testing.T) {
	tasks := &fakeTasks{}
	api := newTestAPI(t, &fakeVolumes{}, tasks, &fakeWorkspaces{})

	task, err := api.CreateTask(context.Background(), &projectv1.CreateTaskRequest{ProjectId: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.CloseTask(context.Background(), task.GetTaskId()); err != nil {
		t.Fatal(err)
	}

	if tasks.created != "p" || tasks.closed != "t1" {
		t.Errorf("created %q, closed %q", tasks.created, tasks.closed)
	}
}

func TestAPINamesTheWorkspaceOnEveryCall(t *testing.T) {
	workspaces := &fakeWorkspaces{}
	api := newTestAPI(t, &fakeVolumes{}, &fakeTasks{}, workspaces)
	ctx := context.Background()

	created, err := api.CreateWorkspace(ctx, &workspacev1.CreateWorkspaceRequest{Name: "n"})
	if err != nil || created.GetName() != "n" {
		t.Fatalf("created, err = %v, %v", created, err)
	}
	w := api.Workspace("w1")
	execID, err := w.Start(ctx, []string{"make"}, 90*time.Second)
	if err != nil || execID != "e1" {
		t.Fatalf("exec id, err = %q, %v", execID, err)
	}
	content, err := w.ReadFile(ctx, "a.txt")
	if err != nil || string(content) != "hi" {
		t.Fatalf("content, err = %q, %v", content, err)
	}
	for name, call := range map[string]func() error{
		"wait": func() error { return api.WaitWorkspace(ctx, "w1") },
		"exec": func() error { return api.Exec(ctx, "w1", "git", "status") },
		"output": func() error {
			_, err := w.Output(ctx, "e1", 3, 4, 5*time.Second)
			return err
		},
		"write":  func() error { return w.WriteFile(ctx, "b.txt", []byte("data")) },
		"delete": func() error { return api.DeleteWorkspace(ctx, "w1") },
	} {
		if err := call(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	if len(workspaces.targets) != 7 {
		t.Errorf("calls = %d", len(workspaces.targets))
	}
	for _, got := range workspaces.targets {
		if got != "p/e/w1" {
			t.Errorf("target = %q", got)
		}
	}
	if r := workspaces.execs[0]; !slices.Equal(r.GetCommand(), []string{"git", "status"}) || r.GetTimeoutSeconds() != execTimeoutSeconds {
		t.Errorf("exec = %v", r)
	}
	if r := workspaces.starts[0]; !slices.Equal(r.GetCommand(), []string{"make"}) || r.GetTimeoutSeconds() != 90 {
		t.Errorf("start = %v", r)
	}
	if r := workspaces.gets[0]; r.GetExecId() != "e1" || r.GetStdoutOffset() != 3 || r.GetStderrOffset() != 4 || r.GetWaitSeconds() != 5 {
		t.Errorf("output = %v", r)
	}
	if r := workspaces.writes[0]; r.GetPath() != "b.txt" || string(r.GetData()) != "data" || workspaces.read != "a.txt" {
		t.Errorf("write = %v, read = %q", r, workspaces.read)
	}
}

func TestAPIReportsFailedCalls(t *testing.T) {
	workspaces := &fakeWorkspaces{err: status.Error(codes.Unavailable, "gone")}
	api := newTestAPI(t, &fakeVolumes{}, &fakeTasks{}, workspaces)
	ctx := context.Background()
	w := api.Workspace("w1")

	_, startErr := w.Start(ctx, []string{"make"}, time.Second)
	_, readErr := w.ReadFile(ctx, "a.txt")
	for name, err := range map[string]error{
		"exec":  api.Exec(ctx, "w1", "true"),
		"start": startErr,
		"read":  readErr,
		"write": w.WriteFile(ctx, "b.txt", nil),
	} {
		if status.Code(err) != codes.Unavailable {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// A command that may have started is not started again.
	if len(workspaces.starts) != 1 {
		t.Errorf("starts = %d", len(workspaces.starts))
	}
}

func TestAPIExecReportsANonZeroExit(t *testing.T) {
	api := newTestAPI(t, &fakeVolumes{}, &fakeTasks{}, &fakeWorkspaces{exit: 2})

	err := api.Exec(context.Background(), "w1", "false")

	if err == nil || !strings.Contains(err.Error(), "exit 2") || !strings.Contains(err.Error(), "fatal: no") {
		t.Errorf("err = %v", err)
	}
}

func TestConnectNeedsAWorkloadIdentityToken(t *testing.T) {
	token := filepath.Join(t.TempDir(), "token")

	if _, err := Connect(context.Background(), "127.0.0.1:1", token, "p", "e"); err == nil {
		t.Error("want error without a token")
	}
	if err := os.WriteFile(token, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	api, err := Connect(context.Background(), "127.0.0.1:1", token, "p", "e")
	if err != nil {
		t.Fatal(err)
	}
	if err := api.Close(); err != nil {
		t.Error(err)
	}
}
