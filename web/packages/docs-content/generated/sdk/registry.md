# Package registry

```go
import "github.com/lon9/minerva/sdk/go/registry"
```

Package registry wraps the generated RegistryService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting. docker push/pull do not go
through this package; they use the registry's /token endpoint. The minerva CLI
(cli/pkg/registry) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Registry field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a registry.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.DeleteRepository`

```go
func (c *Client) DeleteRepository(ctx context.Context, projectID, repository string) (int32, error)
```

DeleteRepository permanently deletes every tag of the repository and returns
how many tags were deleted. Image data is reclaimed later by the registry's
garbage collection.

### `Client.DeleteTag`

```go
func (c *Client) DeleteTag(ctx context.Context, projectID, repository, tag string) error
```

DeleteTag permanently deletes one tag of the repository.

### `Client.ListRepositories`

```go
func (c *Client) ListRepositories(ctx context.Context, projectID string) iter.Seq2[string, error]
```

ListRepositories iterates the Project's repository names in name order,
relative to the Project (the Project id prefix is not included), fetching
the server's pages as they are needed.

### `Client.ListTags`

```go
func (c *Client) ListTags(ctx context.Context, projectID, repository string) iter.Seq2[string, error]
```

ListTags iterates the tags of one repository, fetching pages as they are
needed.

