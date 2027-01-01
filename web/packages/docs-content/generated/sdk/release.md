# Package release

```go
import "github.com/lon9/minerva/sdk/go/release"
```

Package release wraps the generated ReleaseService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/release) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Release field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a release.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CreateRelease`

```go
func (c *Client) CreateRelease(ctx context.Context, req *releasev1.CreateReleaseRequest) (*releasev1.Release, error)
```

CreateRelease records a new Release of an Application from a succeeded
Build. Releases are immutable; to change one, create another.

### `Client.GetRelease`

```go
func (c *Client) GetRelease(ctx context.Context, projectID, environmentID, releaseID string) (*releasev1.Release, error)
```

GetRelease returns the Release identified by releaseID.

### `Client.ListReleases`

```go
func (c *Client) ListReleases(ctx context.Context, projectID, environmentID, applicationID string) iter.Seq2[*releasev1.Release, error]
```

ListReleases lazily iterates every Release of the Application.

### `Client.PromoteRelease`

```go
func (c *Client) PromoteRelease(ctx context.Context, projectID, environmentID, releaseID string) (*releasev1.Release, error)
```

PromoteRelease makes a never-activated Release the Application's active one.

### `Client.RollbackRelease`

```go
func (c *Client) RollbackRelease(ctx context.Context, projectID, environmentID, releaseID string) (*releasev1.Release, error)
```

RollbackRelease makes a previously active (superseded) Release active again.

### `Client.WaitRelease`

```go
func (c *Client) WaitRelease(ctx context.Context, projectID, environmentID, releaseID string, interval time.Duration) (*releasev1.Release, error)
```

WaitRelease polls the Release every interval (a default when not positive)
until it is settled (AVAILABLE, FAILED or STOPPED, ADR-0136). A Release that
is still IN_PROGRESS/AwaitingPromotion has not been promoted, so call this
after PromoteRelease. The Release is returned without an error even when
it FAILED; the caller decides what that means. It also returns while the
Release is IN_PROGRESS for a reason only the user can fix (status.Blocked,
e.g. NonRootRequired), since waiting longer cannot help. It stops with ctx's
error if ctx ends first.

