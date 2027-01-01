// Package workplace creates and removes what one run works in: a Task, and a Workspace that sees
// its own directory of the shared Volume.
//
// A Task does not own a Workspace, so the Workspace's time limit is what removes it if this
// process dies. The Task gives the run a name and lets people supervise it.
package workplace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

const (
	// ResultDir is where a workspace writes; the Application sees it as tasks/<task_id>.
	ResultDir = "/work"
	// SharedDir is where a workspace reads the base repository.
	SharedDir = "/shared"

	// DefaultTTL bounds the Workspace and the Task. It is longer than a run may take.
	DefaultTTL = 70 * time.Minute

	// cleanupTimeout bounds each cleanup call. Two of them must fit in the time the platform
	// gives a Pod to stop.
	cleanupTimeout = 12 * time.Second
)

// API is the part of the minerva API this package uses, bound to one Project and Environment.
type API interface {
	CreateTask(ctx context.Context, req *projectv1.CreateTaskRequest) (*projectv1.Task, error)
	CloseTask(ctx context.Context, taskID string) (*projectv1.Task, error)
	CreateWorkspace(ctx context.Context, req *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error)
	WaitWorkspace(ctx context.Context, workspaceID string) error
	DeleteWorkspace(ctx context.Context, workspaceID string) error
}

// Spec is what every workplace is made from.
type Spec struct {
	ProjectID     string
	EnvironmentID string
	VolumeID      string
	Image         string
	// Plan is the size of the Workspace. Unspecified leaves it to the platform.
	Plan workspacev1.WorkspacePlan
	// Opened, if set, is told of each step of Open, so that what it makes can be found after a crash.
	Opened func(ctx context.Context, made Workplace)
}

// Workplace identifies what Open made.
type Workplace struct {
	TaskID      string
	WorkspaceID string
}

// Manager opens and closes workplaces.
type Manager struct {
	api         API
	spec        Spec
	callTimeout time.Duration
}

// New returns a Manager.
func New(api API, spec Spec) *Manager {
	return &Manager{api: api, spec: spec, callTimeout: cleanupTimeout}
}

// Open makes a workplace for the run and waits until its Workspace is usable. On failure it
// removes what it knows it made. If a create succeeded but its answer was lost (a timeout or a
// cancelled run), the Task or Workspace stays until its time limit.
func (m *Manager) Open(ctx context.Context, runID string) (Workplace, error) {
	task, err := m.api.CreateTask(ctx, &projectv1.CreateTaskRequest{
		ProjectId: m.spec.ProjectID,
		// Kept after the Task closes, so it holds nothing from the issue.
		Description: "agent-orchestrator run " + runID,
		TtlSeconds:  int32(DefaultTTL.Seconds()),
	})
	if err != nil {
		return Workplace{}, fmt.Errorf("create task: %w", err)
	}
	made := Workplace{TaskID: task.GetTaskId()}
	m.opened(ctx, made)

	workspace, err := m.api.CreateWorkspace(ctx, &workspacev1.CreateWorkspaceRequest{
		ProjectId:     m.spec.ProjectID,
		EnvironmentId: m.spec.EnvironmentID,
		Name:          "agent-" + runID,
		Image:         m.spec.Image,
		Plan:          m.spec.Plan,
		Network:       workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_NONE,
		TtlSeconds:    int32(DefaultTTL.Seconds()),
		TaskId:        made.TaskID,
		Volumes: []*workspacev1.WorkspaceVolume{{
			VolumeId:        m.spec.VolumeID,
			MountPath:       ResultDir,
			SharedMountPath: SharedDir,
		}},
	})
	if err != nil {
		return Workplace{}, errors.Join(fmt.Errorf("create workspace: %w", err), m.Close(ctx, made))
	}
	made = Workplace{TaskID: made.TaskID, WorkspaceID: workspace.GetWorkspaceId()}
	m.opened(ctx, made)

	if err := m.api.WaitWorkspace(ctx, made.WorkspaceID); err != nil {
		return Workplace{}, errors.Join(fmt.Errorf("wait for workspace: %w", err), m.Close(ctx, made))
	}
	return made, nil
}

func (m *Manager) opened(ctx context.Context, made Workplace) {
	if m.spec.Opened != nil {
		m.spec.Opened(ctx, made)
	}
}

// Close deletes the Workspace and closes the Task. It runs even if ctx is already cancelled,
// and each call has its own time limit so that one that hangs does not stop the other.
func (m *Manager) Close(ctx context.Context, w Workplace) error {
	call := func(do func(context.Context) error) error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.callTimeout)
		defer cancel()
		// What is gone already, after its time limit or an earlier try, needs no removal.
		if err := do(ctx); status.Code(err) != codes.NotFound {
			return err
		}
		return nil
	}

	var errs []error
	if w.WorkspaceID != "" {
		if err := call(func(ctx context.Context) error { return m.api.DeleteWorkspace(ctx, w.WorkspaceID) }); err != nil {
			errs = append(errs, fmt.Errorf("delete workspace: %w", err))
		}
	}
	if err := call(func(ctx context.Context) error {
		_, err := m.api.CloseTask(ctx, w.TaskID)
		return err
	}); err != nil {
		errs = append(errs, fmt.Errorf("close task: %w", err))
	}
	return errors.Join(errs...)
}
