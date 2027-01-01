# Package build

```go
import "github.com/lon9/minerva/sdk/go/build"
```

Package build wraps the generated BuildService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/build) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Build field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a build.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CancelBuild`

```go
func (c *Client) CancelBuild(ctx context.Context, projectID, environmentID, buildID string) (*buildv1.Build, error)
```

CancelBuild asks the server to stop a PENDING or RUNNING Build.
The request is asynchronous: read the Build again (or WaitBuild) to see it
STOPPED/Cancelled. The server answers FAILED_PRECONDITION for a Build that
already finished.

### `Client.CreateSourceUpload`

```go
func (c *Client) CreateSourceUpload(ctx context.Context, req *buildv1.CreateSourceUploadRequest) (*buildv1.SourceUpload, error)
```

CreateSourceUpload issues a URL to upload local source with (HTTP PUT) and
the reference to build it by, for a BuildSource of the same Project.

### `Client.FollowBuildLogs`

```go
func (c *Client) FollowBuildLogs(ctx context.Context, projectID, environmentID, buildID string) iter.Seq2[string, error]
```

FollowBuildLogs streams a Build's log as it is written, in the shape
GetBuildLogs returns it, and ends when the Build's containers have finished
(ADR-0138). A finished Build streams its archived log. Ranging stops the
stream: break out of the loop or cancel ctx. When the server ends the stream
before the Build does (the access token expired), it is followed again and
only new text is yielded.

### `Client.GetBuild`

```go
func (c *Client) GetBuild(ctx context.Context, projectID, environmentID, buildID string) (*buildv1.Build, error)
```

GetBuild returns the Build identified by buildID.

### `Client.GetBuildLogs`

```go
func (c *Client) GetBuildLogs(ctx context.Context, projectID, environmentID, buildID string) ([]byte, error)
```

GetBuildLogs returns the archived log of a finished Build. The server
answers FAILED_PRECONDITION until the log has been archived.

### `Client.ListBuilds`

```go
func (c *Client) ListBuilds(ctx context.Context, projectID, environmentID, applicationID string) iter.Seq2[*buildv1.Build, error]
```

ListBuilds lazily iterates every Build in the Environment. A non-empty
applicationID restricts the listing to Builds made for that Application.

### `Client.TriggerBuild`

```go
func (c *Client) TriggerBuild(ctx context.Context, req *buildv1.TriggerBuildRequest) (*buildv1.Build, error)
```

TriggerBuild starts a Build in the Environment named by req. Builds are
immutable; to build again, trigger a new one.

### `Client.WaitBuild`

```go
func (c *Client) WaitBuild(ctx context.Context, projectID, environmentID, buildID string, interval time.Duration) (*buildv1.Build, error)
```

WaitBuild polls the Build every interval (a default when not positive)
until it is settled (AVAILABLE, FAILED or STOPPED, ADR-0136; STOPPED is
a cancelled Build) and returns it. A FAILED Build is returned without an
error; the caller decides what that means. It stops with ctx's error if ctx
ends first.

