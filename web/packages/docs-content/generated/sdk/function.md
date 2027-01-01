# Package function

```go
import "github.com/lon9/minerva/sdk/go/function"
```

Package function wraps the generated FunctionService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/function) is the only place that layer of judgment belongs. It never
talks to FunctionPlatformService (internal-only, no CLI/SDK surface).

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Function field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client
```

NewClient builds a function.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.ActivateFunctionVersion`

```go
func (c *Client) ActivateFunctionVersion(ctx context.Context, projectID, environmentID, functionID, versionID string) (*functionv1.Function, error)
```

ActivateFunctionVersion makes versionID the version the Function runs;
both deploy and rollback. Idempotent.

### `Client.CreateFunction`

```go
func (c *Client) CreateFunction(ctx context.Context, req *functionv1.CreateFunctionRequest) (*functionv1.Function, error)
```

CreateFunction creates a Function in the Environment named by req. It
retries while the server answers UNAVAILABLE (the Environment's Namespace is
not there yet) up to the configured attempts, then returns the last error.

### `Client.CreateFunctionVersion`

```go
func (c *Client) CreateFunctionVersion(ctx context.Context, req *functionv1.CreateFunctionVersionRequest) (*functionv1.FunctionVersion, error)
```

CreateFunctionVersion creates an immutable FunctionVersion from a succeeded
Build. It receives no traffic until ActivateFunctionVersion.

### `Client.DeleteFunction`

```go
func (c *Client) DeleteFunction(ctx context.Context, projectID, environmentID, functionID string) error
```

DeleteFunction permanently deletes the Function with its versions, schedules
and public endpoint.

### `Client.DeployFunction`

```go
func (c *Client) DeployFunction(ctx context.Context, req *functionv1.DeployFunctionRequest) (*functionv1.DeployFunctionResponse, error)
```

DeployFunction starts building the source, creating a FunctionVersion and
activating it. It returns at once with the build_id; follow the rollout with
GetFunction and GetFunctionVersion.

### `Client.GetFunction`

```go
func (c *Client) GetFunction(ctx context.Context, projectID, environmentID, functionID string) (*functionv1.Function, error)
```

GetFunction returns the Function identified by functionID.

### `Client.GetFunctionSource`

```go
func (c *Client) GetFunctionSource(ctx context.Context, projectID, environmentID, functionID, versionID string) (*functionv1.GetFunctionSourceResponse, error)
```

GetFunctionSource returns the inline source files a version was deployed
from. An empty versionID means the version the Function currently runs.

### `Client.GetFunctionVersion`

```go
func (c *Client) GetFunctionVersion(ctx context.Context, projectID, environmentID, versionID string) (*functionv1.FunctionVersion, error)
```

GetFunctionVersion returns the FunctionVersion identified by versionID.

### `Client.InvokeFunction`

```go
func (c *Client) InvokeFunction(ctx context.Context, req *functionv1.InvokeFunctionRequest) (*functionv1.InvokeFunctionResponse, error)
```

InvokeFunction calls a Function's public endpoint through the control plane,
forwarding the caller's token (ADR-0113). It is the trial-run path the Web
Console uses; scripts normally call the Function's URL directly.

### `Client.ListFunctionVersions`

```go
func (c *Client) ListFunctionVersions(ctx context.Context, projectID, environmentID, functionID string) iter.Seq2[*functionv1.FunctionVersion, error]
```

ListFunctionVersions lazily iterates the Function's versions, newest first.

### `Client.ListFunctions`

```go
func (c *Client) ListFunctions(ctx context.Context, projectID, environmentID string) iter.Seq2[*functionv1.Function, error]
```

ListFunctions lazily iterates every Function in the Environment.

### `Client.UpdateFunction`

```go
func (c *Client) UpdateFunction(ctx context.Context, req *functionv1.UpdateFunctionRequest) (*functionv1.Function, error)
```

UpdateFunction replaces the settings of the Function named by req as a
whole.

### `Client.WaitFunctionVersion`

```go
func (c *Client) WaitFunctionVersion(ctx context.Context, projectID, environmentID, functionID, buildID string, interval time.Duration) (*functionv1.FunctionVersion, error)
```

WaitFunctionVersion waits for the FunctionVersion that DeployFunction's
Build (buildID) produces: it polls every interval (a default when not
positive) until that version exists and is settled (AVAILABLE, FAILED or
STOPPED, such as superseded; ADR-0136), and returns it. The version appears
only after the Build succeeds, so wait for the Build first; a failed Build
never produces one and this would wait until ctx ends. A FAILED version is
returned without an error. It stops with ctx's error if ctx ends first.

### `Option`

```go
type Option func(*Client)
```

Option customizes a Client.

### `WithCreateRetry`

```go
func WithCreateRetry(attempts int, backoff time.Duration) Option
```

WithCreateRetry sets how many times CreateFunction is attempted in total
(attempts >= 1) and the fixed delay between attempts when the server answers
UNAVAILABLE.

