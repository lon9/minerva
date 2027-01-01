# Package databaseplatform

```go
import "github.com/lon9/minerva/sdk/go/databaseplatform"
```

Package databaseplatform wraps the generated DatabasePlatformAdminService
gRPC stub (database-service-design.md 5.1) with a 1:1, UX-free client:
no confirmation prompts, no output formatting - mirrors sdk/go/routingplatform's
shape, for Database Service's Operator-facing RPC surface. cli-operator is the
only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's DatabasePlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a databaseplatform.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired).

The connection must reach DatabasePlatformAdminService through Traefik's
internal entryPoint (ForwardAuth-guarded). Dialing database-admin's
internal listener directly bypasses the ForwardAuth middleware that sets the
trusted-caller headers the is_operator guard depends on, so the RPCs will be
rejected as unable to identify their caller.

### `Client.ForceStopDatabase`

```go
func (c *Client) ForceStopDatabase(ctx context.Context, projectID, environmentID, databaseID, reason string) error
```

ForceStopDatabase hibernates a Database regardless of its owner's wishes.
reason is required; it is written to the owning Project's audit log.

### `Client.ListDatabasesAcrossProjects`

```go
func (c *Client) ListDatabasesAcrossProjects(ctx context.Context, projectID string) iter.Seq2[*databasev1.DatabaseSummary, error]
```

ListDatabasesAcrossProjects lazily iterates Databases of every Project
on every workload cluster. An empty projectID means no Project filter.
A cluster that cannot be reached surfaces as an error, never as a shorter
list.

