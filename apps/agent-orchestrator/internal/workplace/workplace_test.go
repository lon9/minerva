package workplace

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

type fakeAPI struct {
	calls     []string
	hang      string
	fail      map[string]error
	workspace *workspacev1.CreateWorkspaceRequest
}

func (f *fakeAPI) call(ctx context.Context, name string) error {
	f.calls = append(f.calls, name)
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.hang == name {
		<-ctx.Done()
		return ctx.Err()
	}
	return f.fail[name]
}

func (f *fakeAPI) CreateTask(ctx context.Context, _ *projectv1.CreateTaskRequest) (*projectv1.Task, error) {
	return &projectv1.Task{TaskId: "t1"}, f.call(ctx, "CreateTask")
}

func (f *fakeAPI) CloseTask(ctx context.Context, _ string) (*projectv1.Task, error) {
	return nil, f.call(ctx, "CloseTask")
}

func (f *fakeAPI) CreateWorkspace(ctx context.Context, req *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error) {
	f.workspace = req
	return &workspacev1.Workspace{WorkspaceId: "w1"}, f.call(ctx, "CreateWorkspace")
}

func (f *fakeAPI) WaitWorkspace(ctx context.Context, _ string) error {
	return f.call(ctx, "WaitWorkspace")
}

func (f *fakeAPI) DeleteWorkspace(ctx context.Context, _ string) error {
	return f.call(ctx, "DeleteWorkspace")
}

func newManager(api API) *Manager {
	return New(api, Spec{ProjectID: "p1", EnvironmentID: "e1", VolumeID: "v1", Image: "img", Plan: workspacev1.WorkspacePlan_WORKSPACE_PLAN_MEDIUM})
}

func TestOpenCreatesATaskAndAWorkspaceOnItsDirectory(t *testing.T) {
	api := &fakeAPI{}
	w, err := newManager(api).Open(context.Background(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if w.TaskID != "t1" || w.WorkspaceID != "w1" {
		t.Errorf("workplace = %+v", w)
	}
	req := api.workspace
	if req.GetTaskId() != "t1" || req.GetTtlSeconds() <= 0 || req.GetName() != "agent-abc" {
		t.Errorf("request = %v", req)
	}
	if v := req.GetVolumes(); len(v) != 1 || v[0].GetVolumeId() != "v1" || v[0].GetMountPath() != ResultDir || v[0].GetSharedMountPath() != SharedDir {
		t.Errorf("volumes = %v", v)
	}
	if req.GetPlan() != workspacev1.WorkspacePlan_WORKSPACE_PLAN_MEDIUM {
		t.Errorf("plan = %v", req.GetPlan())
	}
	if req.GetNetwork() != workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_NONE {
		t.Errorf("network = %v", req.GetNetwork())
	}
}

// A crash can come after each step.
func TestOpenTellsWhatItMadeAtOnce(t *testing.T) {
	api := &fakeAPI{}
	m := newManager(api)
	var told []Workplace
	m.spec.Opened = func(_ context.Context, made Workplace) {
		told = append(told, made)
		if len(api.calls) != len(told) {
			t.Errorf("told after %v", api.calls)
		}
	}

	if _, err := m.Open(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(told, []Workplace{{TaskID: "t1"}, {TaskID: "t1", WorkspaceID: "w1"}}) {
		t.Errorf("told %+v", told)
	}
}

func TestCloseAcceptsWhatIsGone(t *testing.T) {
	gone := status.Error(codes.NotFound, "gone")
	api := &fakeAPI{fail: map[string]error{"DeleteWorkspace": gone, "CloseTask": gone}}

	if err := newManager(api).Close(context.Background(), Workplace{TaskID: "t1", WorkspaceID: "w1"}); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestOpenLeavesNothingBehindOnFailure(t *testing.T) {
	cases := map[string][]string{
		"CreateTask":      {"CreateTask"},
		"CreateWorkspace": {"CreateTask", "CreateWorkspace", "CloseTask"},
		"WaitWorkspace":   {"CreateTask", "CreateWorkspace", "WaitWorkspace", "DeleteWorkspace", "CloseTask"},
	}
	for failing, want := range cases {
		t.Run(failing, func(t *testing.T) {
			boom := errors.New("boom")
			api := &fakeAPI{fail: map[string]error{failing: boom}}

			_, err := newManager(api).Open(context.Background(), "abc")

			if !errors.Is(err, boom) {
				t.Errorf("err = %v", err)
			}
			if !slices.Equal(api.calls, want) {
				t.Errorf("calls = %v, want %v", api.calls, want)
			}
		})
	}
}

func TestCloseRunsEvenAfterTheRunWasCancelled(t *testing.T) {
	api := &fakeAPI{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := newManager(api).Close(ctx, Workplace{TaskID: "t1", WorkspaceID: "w1"})

	if err != nil || !slices.Equal(api.calls, []string{"DeleteWorkspace", "CloseTask"}) {
		t.Errorf("err = %v, calls = %v", err, api.calls)
	}
}

func TestCloseClosesTheTaskWhenDeleteFails(t *testing.T) {
	boom := errors.New("boom")
	api := &fakeAPI{fail: map[string]error{"DeleteWorkspace": boom}}

	err := newManager(api).Close(context.Background(), Workplace{TaskID: "t1", WorkspaceID: "w1"})

	if !errors.Is(err, boom) || !slices.Contains(api.calls, "CloseTask") {
		t.Errorf("err = %v, calls = %v", err, api.calls)
	}
}

func TestCloseStillClosesTheTaskWhenDeleteHangs(t *testing.T) {
	api := &fakeAPI{hang: "DeleteWorkspace"}
	m := newManager(api)
	m.callTimeout = 10 * time.Millisecond

	err := m.Close(context.Background(), Workplace{TaskID: "t1", WorkspaceID: "w1"})

	if !errors.Is(err, context.DeadlineExceeded) || !slices.Equal(api.calls, []string{"DeleteWorkspace", "CloseTask"}) {
		t.Errorf("err = %v, calls = %v", err, api.calls)
	}
	if strings.Contains(err.Error(), "close task") {
		t.Errorf("CloseTask failed too: %v", err)
	}
}
