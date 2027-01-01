# Package workspace

```go
import "github.com/lon9/minerva/sdk/go/workspace"
```

Package workspace wraps the generated WorkspaceService gRPC stub
(docs/design/workspace-design.md) with a 1:1, UX-free client.

## Functions

### `ResourceStatus`

```go
func ResourceStatus(w *workspacev1.Workspace) *commonv1.ResourceStatus
```

ResourceStatus returns the workspace's status for the rules in sdk/go/status
(ADR-0136).

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the paas.Client.Workspace field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client
```

NewClient builds a Client on top of an already-dialed connection.

### `Client.CreateWorkspace`

```go
func (c *Client) CreateWorkspace(ctx context.Context, req *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error)
```

CreateWorkspace creates a workspace, retrying while the server answers
UNAVAILABLE. It returns before the workspace can run commands: follow it
with WaitWorkspace.

### `Client.DeleteWorkspace`

```go
func (c *Client) DeleteWorkspace(ctx context.Context, projectID, environmentID, workspaceID string) error
```

DeleteWorkspace deletes the workspace and its files.

### `Client.ExecCommand`

```go
func (c *Client) ExecCommand(ctx context.Context, req *workspacev1.ExecCommandRequest) (*workspacev1.ExecCommandResponse, error)
```

ExecCommand runs one command. It is never retried: sending it again runs it
again.

### `Client.GetExec`

```go
func (c *Client) GetExec(ctx context.Context, req *workspacev1.GetExecRequest) (*workspacev1.GetExecResponse, error)
```

GetExec reads the state and output of a command started by StartExec.
It may wait up to wait_seconds for the command to end, so its deadline is
that plus a margin.

### `Client.GetWorkspace`

```go
func (c *Client) GetWorkspace(ctx context.Context, projectID, environmentID, workspaceID string) (*workspacev1.Workspace, error)
```

GetWorkspace returns the workspace identified by workspaceID.

### `Client.ListWorkspaceImages`

```go
func (c *Client) ListWorkspaceImages(ctx context.Context, projectID string) (*workspacev1.ListWorkspaceImagesResponse, error)
```

ListWorkspaceImages returns the images a workspace of the Project may use.

### `Client.ListWorkspaces`

```go
func (c *Client) ListWorkspaces(ctx context.Context, projectID, environmentID string) iter.Seq2[*workspacev1.Workspace, error]
```

ListWorkspaces lazily iterates every workspace in the Environment.

### `Client.ReadFile`

```go
func (c *Client) ReadFile(ctx context.Context, req *workspacev1.ReadFileRequest) (*workspacev1.ReadFileResponse, error)
```

ReadFile reads a file under the workspace's working directory.

### `Client.StartExec`

```go
func (c *Client) StartExec(ctx context.Context, req *workspacev1.StartExecRequest) (*workspacev1.StartExecResponse, error)
```

StartExec starts a command that may outlive the call and returns its
exec_id. It is never retried: sending it again starts the command again.

### `Client.WaitWorkspace`

```go
func (c *Client) WaitWorkspace(ctx context.Context, projectID, environmentID, workspaceID string, interval time.Duration) (*workspacev1.Workspace, error)
```

WaitWorkspace polls every interval (a default when not positive) until the
workspace is settled: AVAILABLE, or FAILED with the reason. It stops with
ctx's error if ctx ends first.

### `Client.WriteFile`

```go
func (c *Client) WriteFile(ctx context.Context, req *workspacev1.WriteFileRequest) (*workspacev1.WriteFileResponse, error)
```

WriteFile writes a file under the workspace's working directory.

### `Option`

```go
type Option func(*Client)
```

Option customizes a Client.

### `WithCreateRetry`

```go
func WithCreateRetry(attempts int, backoff time.Duration) Option
```

WithCreateRetry sets how many times CreateWorkspace is attempted in total
(attempts >= 1) and the fixed delay between attempts when the server answers
UNAVAILABLE.

