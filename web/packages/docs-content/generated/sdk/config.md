# Package config

```go
import "github.com/lon9/minerva/sdk/go/config"
```

Package config wraps the generated ConfigService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/configrevision) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Config field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a config.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CreateConfigRevision`

```go
func (c *Client) CreateConfigRevision(ctx context.Context, req *configv1.CreateConfigRevisionRequest) (*configv1.ConfigRevision, error)
```

CreateConfigRevision creates the next immutable revision of the named
config. The returned revision carries only the names and versions of the
secrets it references, never a value.

### `Client.DeleteConfigRevision`

```go
func (c *Client) DeleteConfigRevision(ctx context.Context, projectID, environmentID, name string) error
```

DeleteConfigRevision permanently deletes one revision and its secret values.
It fails with FAILED_PRECONDITION while a Release still references it.

### `Client.GetConfigRevision`

```go
func (c *Client) GetConfigRevision(ctx context.Context, projectID, environmentID, name string) (*configv1.ConfigRevision, error)
```

GetConfigRevision returns the revision called name
(<config_name>-<revision>).

### `Client.ListConfigRevisions`

```go
func (c *Client) ListConfigRevisions(ctx context.Context, projectID, environmentID, configName string) iter.Seq2[*configv1.ConfigRevision, error]
```

ListConfigRevisions lazily iterates the revisions in the Environment.
A non-empty configName restricts it to that config's revisions.

