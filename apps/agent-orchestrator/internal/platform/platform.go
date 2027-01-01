// Package platform binds sdk/go to the orchestrator's Project and Environment.
package platform

import (
	"context"
	"fmt"
	"iter"
	"os"
	"strings"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	paas "github.com/lon9/minerva/sdk/go"
	"github.com/lon9/minerva/sdk/go/auth"
	"github.com/lon9/minerva/sdk/go/status"
)

const (
	pollInterval = 2 * time.Second
	// startTimeout is how long a Workspace may take to start. Some failures (no node has room)
	// never settle, and the run holds the only slot while it waits.
	startTimeout = 5 * time.Minute
	// execTimeoutSeconds is the longest one short command may take.
	execTimeoutSeconds = 45
)

// API calls the minerva API as the ServiceAccount bound to this Application (Workload Identity).
type API struct {
	client        *paas.Client
	projectID     string
	environmentID string
}

// Connect dials the platform at apiURL, which the platform sets on every Application. tokenPath
// is where the platform mounts the workload identity token.
func Connect(ctx context.Context, apiURL, tokenPath, projectID, environmentID string) (*API, error) {
	if _, err := os.Stat(tokenPath); err != nil {
		return nil, fmt.Errorf("workload identity token: %w", err)
	}
	client, err := paas.NewClient(ctx,
		paas.WithEndpoint(apiURL),
		paas.WithTokenSource(&auth.Resolver{GatewayURL: apiURL, WorkloadIdentityTokenPath: tokenPath}))
	if err != nil {
		return nil, err
	}
	return &API{client: client, projectID: projectID, environmentID: environmentID}, nil
}

// Close closes the connection.
func (a *API) Close() error { return a.client.Close() }

// VolumeID finds the Volume of the Environment with the given name.
func (a *API) VolumeID(ctx context.Context, name string) (string, error) {
	return volumeID(a.client.Application.ListVolumes(ctx, a.projectID, a.environmentID), name)
}

func volumeID(volumes iter.Seq2[*applicationv1.Volume, error], name string) (string, error) {
	for volume, err := range volumes {
		if err != nil {
			return "", fmt.Errorf("list volumes: %w", err)
		}
		if volume.GetName() == name {
			return volume.GetVolumeId(), nil
		}
	}
	return "", fmt.Errorf("no Volume named %q in this Environment", name)
}

// CreateTask creates a Task.
func (a *API) CreateTask(ctx context.Context, req *projectv1.CreateTaskRequest) (*projectv1.Task, error) {
	return a.client.Project.CreateTask(ctx, req)
}

// CloseTask closes a Task.
func (a *API) CloseTask(ctx context.Context, taskID string) (*projectv1.Task, error) {
	return a.client.Project.CloseTask(ctx, taskID)
}

// CreateWorkspace creates a Workspace.
func (a *API) CreateWorkspace(ctx context.Context, req *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error) {
	return a.client.Workspace.CreateWorkspace(ctx, req)
}

// WaitWorkspace waits until the Workspace is usable.
func (a *API) WaitWorkspace(ctx context.Context, workspaceID string) error {
	get := func(ctx context.Context) (*workspacev1.Workspace, error) {
		return a.client.Workspace.GetWorkspace(ctx, a.projectID, a.environmentID, workspaceID)
	}
	return waitAvailable(ctx, get, pollInterval, startTimeout)
}

// waitAvailable polls until the Workspace is available, has failed, needs a person, or timeout
// passes. The error names the last reason the platform gave.
func waitAvailable(ctx context.Context, get func(context.Context) (*workspacev1.Workspace, error), interval, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var last *commonv1.ResourceStatus
	for {
		w, err := get(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			return err
		case err == nil:
			last = w.GetStatus()
			if last.GetPhase() == commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE {
				return nil
			}
			if status.Settled(last) || status.Blocked(last) {
				return fmt.Errorf("workspace is not available: %s: %s", last.GetReason(), last.GetMessage())
			}
		}
		select {
		case <-ctx.Done():
			// Most often there is no room for it now.
			return fault.Mark(fmt.Errorf("workspace did not start (%s: %s): %w", last.GetReason(), last.GetMessage(), ctx.Err()), fault.Temporary)
		case <-ticker.C:
		}
	}
}

// DeleteWorkspace deletes a Workspace.
func (a *API) DeleteWorkspace(ctx context.Context, workspaceID string) error {
	return a.client.Workspace.DeleteWorkspace(ctx, a.projectID, a.environmentID, workspaceID)
}

// Exec runs a short command in a Workspace and reports a non-zero exit as an error.
func (a *API) Exec(ctx context.Context, workspaceID string, command ...string) error {
	resp, err := a.client.Workspace.ExecCommand(ctx, &workspacev1.ExecCommandRequest{
		ProjectId: a.projectID, EnvironmentId: a.environmentID, WorkspaceId: workspaceID, Command: command,
		TimeoutSeconds: execTimeoutSeconds,
	})
	if err != nil {
		return err
	}
	return commandError(resp)
}

// maxStderrBytes keeps the reason of a failure, which git prints last, and little else: the
// workspace chooses what is printed, and the error is shown and logged.
const maxStderrBytes = 512

func commandError(resp *workspacev1.ExecCommandResponse) error {
	if resp.ExitCode != nil && resp.GetExitCode() == 0 {
		return nil
	}
	stderr := resp.GetStderr()
	stderr = strings.ToValidUTF8(stderr[max(0, len(stderr)-maxStderrBytes):], "")
	return fmt.Errorf("command failed (exit %d, timed out %t): %s", resp.GetExitCode(), resp.GetTimedOut(), stderr)
}

// Workspace is one Workspace as the agent's tools use it.
type Workspace struct {
	api *API
	id  string
}

// Workspace returns the Workspace with the given id.
func (a *API) Workspace(workspaceID string) *Workspace {
	return &Workspace{api: a, id: workspaceID}
}

// Start runs a command that may outlive the call. It is not repeated.
func (w *Workspace) Start(ctx context.Context, command []string, timeout time.Duration) (string, error) {
	resp, err := w.api.client.Workspace.StartExec(ctx, &workspacev1.StartExecRequest{
		ProjectId: w.api.projectID, EnvironmentId: w.api.environmentID, WorkspaceId: w.id,
		Command: command, TimeoutSeconds: int32(timeout.Seconds()),
	})
	if err != nil {
		return "", err
	}
	return resp.GetExecId(), nil
}

// Output reads a command's state and output, waiting up to wait for it to end.
func (w *Workspace) Output(ctx context.Context, execID string, stdoutOffset, stderrOffset int64, wait time.Duration) (*workspacev1.GetExecResponse, error) {
	return w.api.client.Workspace.GetExec(ctx, &workspacev1.GetExecRequest{
		ProjectId: w.api.projectID, EnvironmentId: w.api.environmentID, WorkspaceId: w.id, ExecId: execID,
		StdoutOffset: stdoutOffset, StderrOffset: stderrOffset, WaitSeconds: int32(wait.Seconds()),
	})
}

// ReadFile reads a file under the Workspace's working directory.
func (w *Workspace) ReadFile(ctx context.Context, path string) ([]byte, error) {
	resp, err := w.api.client.Workspace.ReadFile(ctx, &workspacev1.ReadFileRequest{
		ProjectId: w.api.projectID, EnvironmentId: w.api.environmentID, WorkspaceId: w.id, Path: path,
	})
	if err != nil {
		return nil, err
	}
	return fileContent(resp), nil
}

func fileContent(resp *workspacev1.ReadFileResponse) []byte {
	if text, ok := resp.GetContent().(*workspacev1.ReadFileResponse_Text); ok {
		return []byte(text.Text)
	}
	return resp.GetData()
}

// WriteFile replaces a file under the Workspace's working directory.
func (w *Workspace) WriteFile(ctx context.Context, path string, content []byte) error {
	_, err := w.api.client.Workspace.WriteFile(ctx, &workspacev1.WriteFileRequest{
		ProjectId: w.api.projectID, EnvironmentId: w.api.environmentID, WorkspaceId: w.id, Path: path,
		Content: &workspacev1.WriteFileRequest_Data{Data: content},
	})
	return err
}
