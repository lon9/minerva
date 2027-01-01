# Package project

```go
import "github.com/lon9/minerva/sdk/go/project"
```

Package project wraps the generated ProjectService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
confirmation prompts, no output formatting, just proto-faithful methods plus
List* pagination hidden behind sdk/go/internal/paging iterators. The minerva CLI
(cli/pkg/project) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Project field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a project.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CloseTask`

```go
func (c *Client) CloseTask(ctx context.Context, taskID string) (*projectv1.Task, error)
```

CloseTask permanently deletes what the Task and its children own. It returns
while the cleanup is still running; the returned status says so.

### `Client.CreateEnvironment`

```go
func (c *Client) CreateEnvironment(ctx context.Context, req *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error)
```

CreateEnvironment creates the Environment described by req (ProjectId and
Name, optionally the paas.dev/managed-by label).

### `Client.CreateProject`

```go
func (c *Client) CreateProject(ctx context.Context, name, organizationID string) (*projectv1.Project, error)
```

CreateProject creates a Project named name under organizationID. The caller
must be a member of organizationID (ADR-0058 Decision 4).

### `Client.CreateTask`

```go
func (c *Client) CreateTask(ctx context.Context, req *projectv1.CreateTaskRequest) (*projectv1.Task, error)
```

CreateTask creates a Task (ADR-0157): a unit of temporary work that deletes
the Environments created with its task_id when it expires or is closed.
TtlSeconds 0 means 24 hours.

### `Client.DeleteEnvironment`

```go
func (c *Client) DeleteEnvironment(ctx context.Context, projectID, environmentID string) error
```

DeleteEnvironment deletes the Environment identified by environmentID under
projectID.

### `Client.DeleteProject`

```go
func (c *Client) DeleteProject(ctx context.Context, projectID string) error
```

DeleteProject deletes the Project identified by projectID.

### `Client.DisableService`

```go
func (c *Client) DisableService(ctx context.Context, projectID, serviceName string) error
```

DisableService removes serviceName's enablement from projectID. RoleBindings
the service was granted are left in place.

### `Client.EnableService`

```go
func (c *Client) EnableService(ctx context.Context, projectID, serviceName string) (*projectv1.EnabledService, error)
```

EnableService enables serviceName for projectID (ADR-0030). The server also
enables any missing OPT_IN hard dependencies.

### `Client.ExtendTask`

```go
func (c *Client) ExtendTask(ctx context.Context, req *projectv1.ExtendTaskRequest) (*projectv1.Task, error)
```

ExtendTask moves an open Task's expiry to req.TtlSeconds from now. It only
moves it later.

### `Client.GetEnvironment`

```go
func (c *Client) GetEnvironment(ctx context.Context, projectID, environmentID string) (*projectv1.Environment, error)
```

GetEnvironment returns the Environment identified by environmentID under
projectID.

### `Client.GetProject`

```go
func (c *Client) GetProject(ctx context.Context, projectID string) (*projectv1.Project, error)
```

GetProject returns the Project identified by projectID.

### `Client.GetTask`

```go
func (c *Client) GetTask(ctx context.Context, projectID, taskID string) (*projectv1.Task, error)
```

GetTask returns the Task identified by taskID under projectID.

### `Client.ListAvailableServices`

```go
func (c *Client) ListAvailableServices(ctx context.Context, projectID string) ([]*projectv1.AvailableService, error)
```

ListAvailableServices returns the services projectID can enable with
EnableService, with their descriptions and dependencies. The registry is
small, so the RPC is not paginated.

### `Client.ListEnabledServices`

```go
func (c *Client) ListEnabledServices(ctx context.Context, projectID string) ([]*projectv1.EnabledService, error)
```

ListEnabledServices returns the services currently enabled for projectID.
The registry is small, so the RPC is not paginated.

### `Client.ListEnvironments`

```go
func (c *Client) ListEnvironments(ctx context.Context, projectID string) iter.Seq2[*projectv1.Environment, error]
```

ListEnvironments lazily iterates every Environment owned by projectID.

### `Client.ListProjects`

```go
func (c *Client) ListProjects(ctx context.Context) iter.Seq2[*projectv1.Project, error]
```

ListProjects lazily iterates every Project.

### `Client.ListTasks`

```go
func (c *Client) ListTasks(ctx context.Context, projectID string) iter.Seq2[*projectv1.Task, error]
```

ListTasks lazily iterates the Tasks of projectID, newest first.

### `Client.UndeleteProject`

```go
func (c *Client) UndeleteProject(ctx context.Context, projectID string) (*projectv1.Project, error)
```

UndeleteProject cancels a pending deletion of projectID during its grace
period and returns the restored Project. It fails with FailedPrecondition
once the grace period has ended.

### `Client.UpdateEnvironment`

```go
func (c *Client) UpdateEnvironment(ctx context.Context, req *projectv1.UpdateEnvironmentRequest) (*projectv1.Environment, error)
```

UpdateEnvironment changes the fields of req.Resource named in req.UpdateMask
and returns the Environment. Only "name" can be changed. It fails with
AlreadyExists when another Environment of the Project has that name.
A non-empty req.Resource.Etag makes the call fail with Aborted when the
Environment changed since that version was read.

### `Client.UpdateProject`

```go
func (c *Client) UpdateProject(ctx context.Context, projectID, name, etag string) (*projectv1.Project, error)
```

UpdateProject renames the ACTIVE Project identified by projectID and returns
it. Only the name can change. It fails with FailedPrecondition for a Project
pending deletion and InvalidArgument for an empty name. etag is the one read
from the Project; a stale one fails with Aborted.

### `Client.WaitEnvironment`

```go
func (c *Client) WaitEnvironment(ctx context.Context, projectID, environmentID string, interval time.Duration) (*projectv1.Environment, error)
```

WaitEnvironment polls GetEnvironment until the Environment is settled or
blocked, or waits for the user's next step (no workload yet).

### `Client.WaitServiceActive`

```go
func (c *Client) WaitServiceActive(ctx context.Context, projectID, serviceName string, interval time.Duration) (*projectv1.EnabledService, error)
```

WaitServiceActive polls every interval (a default when not positive)
until authorization has applied serviceName's enablement, and returns it.
Calls to the service may be refused before that, and calling it to find out
keeps the refusal cached for a few seconds. It stops with ctx's error if ctx
ends first.

