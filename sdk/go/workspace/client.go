// Package workspace wraps the generated WorkspaceService gRPC stub
// (docs/design/workspace-design.md) with a 1:1, UX-free client.
package workspace

import (
	"context"
	"iter"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	sdkstatus "github.com/lon9/minerva/sdk/go/status"
)

// Client is the paas.Client.Workspace field's type.
type Client struct {
	svc workspacev1.WorkspaceServiceClient

	createAttempts int
	createBackoff  time.Duration
}

// Default CreateWorkspace retry policy: the first workload of an Environment returns UNAVAILABLE
// until the Orchestrator has created the Namespace.
const (
	defaultCreateAttempts = 5
	defaultCreateBackoff  = time.Second
)

// maxReadFileResponse lets ReadFile receive the largest file the server returns (4 MiB) with its
// envelope, over gRPC's default of 4 MiB.
const maxReadFileResponse = 8 << 20

// A call that runs in the Pod may take longer than the 30 s a call gets by default: the server
// allows a command 30 s unless asked otherwise, and at most 45 s. Its deadline is that limit
// plus a margin for the answer to come back.
const (
	defaultCommandTimeout = 30 * time.Second
	maxCommandTimeout     = 45 * time.Second
	answerMargin          = 15 * time.Second
)

// withCommandDeadline leaves a deadline the caller already set.
func withCommandDeadline(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, limit+answerMargin)
}

// Option customizes a Client.
type Option func(*Client)

// WithCreateRetry sets how many times CreateWorkspace is attempted in total (attempts >= 1) and
// the fixed delay between attempts when the server answers UNAVAILABLE.
func WithCreateRetry(attempts int, backoff time.Duration) Option {
	return func(c *Client) {
		c.createAttempts = max(attempts, 1)
		c.createBackoff = backoff
	}
}

// NewClient builds a Client on top of an already-dialed connection.
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client {
	c := &Client{
		svc:            workspacev1.NewWorkspaceServiceClient(cc),
		createAttempts: defaultCreateAttempts,
		createBackoff:  defaultCreateBackoff,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// CreateWorkspace creates a workspace, retrying while the server answers UNAVAILABLE. It returns
// before the workspace can run commands: follow it with WaitWorkspace.
func (c *Client) CreateWorkspace(ctx context.Context, req *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error) {
	for attempt := 1; ; attempt++ {
		ws, err := c.svc.CreateWorkspace(ctx, req)
		if status.Code(err) != codes.Unavailable || attempt >= c.createAttempts {
			return ws, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.createBackoff):
		}
	}
}

// GetWorkspace returns the workspace identified by workspaceID.
func (c *Client) GetWorkspace(ctx context.Context, projectID, environmentID, workspaceID string) (*workspacev1.Workspace, error) {
	return c.svc.GetWorkspace(ctx, &workspacev1.GetWorkspaceRequest{ProjectId: projectID, EnvironmentId: environmentID, WorkspaceId: workspaceID})
}

// ListWorkspaces lazily iterates every workspace in the Environment.
func (c *Client) ListWorkspaces(ctx context.Context, projectID, environmentID string) iter.Seq2[*workspacev1.Workspace, error] {
	return paging.All(func(pageToken string) ([]*workspacev1.Workspace, string, error) {
		resp, err := c.svc.ListWorkspaces(ctx, &workspacev1.ListWorkspacesRequest{ProjectId: projectID, EnvironmentId: environmentID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Workspaces, resp.NextPageToken, nil
	})
}

// ListWorkspaceImages returns the images a workspace of the Project may use.
func (c *Client) ListWorkspaceImages(ctx context.Context, projectID string) (*workspacev1.ListWorkspaceImagesResponse, error) {
	return c.svc.ListWorkspaceImages(ctx, &workspacev1.ListWorkspaceImagesRequest{ProjectId: projectID})
}

// DeleteWorkspace deletes the workspace and its files.
func (c *Client) DeleteWorkspace(ctx context.Context, projectID, environmentID, workspaceID string) error {
	_, err := c.svc.DeleteWorkspace(ctx, &workspacev1.DeleteWorkspaceRequest{ProjectId: projectID, EnvironmentId: environmentID, WorkspaceId: workspaceID})
	return err
}

// ExecCommand runs one command. It is never retried: sending it again runs it again.
func (c *Client) ExecCommand(ctx context.Context, req *workspacev1.ExecCommandRequest) (*workspacev1.ExecCommandResponse, error) {
	limit := time.Duration(req.GetTimeoutSeconds()) * time.Second
	if limit <= 0 {
		limit = defaultCommandTimeout
	}
	ctx, cancel := withCommandDeadline(ctx, limit)
	defer cancel()
	return c.svc.ExecCommand(ctx, req)
}

// StartExec starts a command that may outlive the call and returns its exec_id. It is never
// retried: sending it again starts the command again.
func (c *Client) StartExec(ctx context.Context, req *workspacev1.StartExecRequest) (*workspacev1.StartExecResponse, error) {
	return c.svc.StartExec(ctx, req)
}

// GetExec reads the state and output of a command started by StartExec. It may wait up to
// wait_seconds for the command to end, so its deadline is that plus a margin.
func (c *Client) GetExec(ctx context.Context, req *workspacev1.GetExecRequest) (*workspacev1.GetExecResponse, error) {
	ctx, cancel := withCommandDeadline(ctx, time.Duration(req.GetWaitSeconds())*time.Second)
	defer cancel()
	return c.svc.GetExec(ctx, req)
}

// WriteFile writes a file under the workspace's working directory.
func (c *Client) WriteFile(ctx context.Context, req *workspacev1.WriteFileRequest) (*workspacev1.WriteFileResponse, error) {
	ctx, cancel := withCommandDeadline(ctx, maxCommandTimeout)
	defer cancel()
	return c.svc.WriteFile(ctx, req)
}

// ReadFile reads a file under the workspace's working directory.
func (c *Client) ReadFile(ctx context.Context, req *workspacev1.ReadFileRequest) (*workspacev1.ReadFileResponse, error) {
	ctx, cancel := withCommandDeadline(ctx, maxCommandTimeout)
	defer cancel()
	return c.svc.ReadFile(ctx, req, grpc.MaxCallRecvMsgSize(maxReadFileResponse))
}

// ResourceStatus returns the workspace's status for the rules in sdk/go/status (ADR-0136).
func ResourceStatus(w *workspacev1.Workspace) *commonv1.ResourceStatus { return w.GetStatus() }

// WaitWorkspace polls every interval (a default when not positive) until the workspace is settled:
// AVAILABLE, or FAILED with the reason. It stops with ctx's error if ctx ends first.
func (c *Client) WaitWorkspace(ctx context.Context, projectID, environmentID, workspaceID string, interval time.Duration) (*workspacev1.Workspace, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*workspacev1.Workspace, error) {
			return c.GetWorkspace(ctx, projectID, environmentID, workspaceID)
		},
		func(w *workspacev1.Workspace) bool { return sdkstatus.Settled(ResourceStatus(w)) })
}
