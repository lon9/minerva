# Package functionplatform

```go
import "github.com/lon9/minerva/sdk/go/functionplatform"
```

Package functionplatform wraps the generated FunctionPlatformAdminService gRPC
stub (function-design.md 6章) with a 1:1, UX-free client: no output formatting,
just proto-faithful methods - mirrors sdk/go/routingplatform's shape, for
Function Service's Operator-facing RPC surface.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's FunctionPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a functionplatform.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired).

The connection must reach FunctionPlatformAdminService through Traefik's
internal entryPoint (ForwardAuth-guarded). Dialing function-admin's
internal listener directly bypasses the ForwardAuth middleware that sets the
trusted-caller headers the is_operator guard depends on, so the RPCs will be
rejected as unable to identify their caller.

### `Client.ListFunctionsAcrossProjects`

```go
func (c *Client) ListFunctionsAcrossProjects(ctx context.Context, projectID string) iter.Seq2[*functionv1.FunctionSummary, error]
```

ListFunctionsAcrossProjects lazily iterates Functions of every Project
on every workload cluster. An empty projectID means no Project filter.
A cluster that cannot be reached surfaces as an error, never as a shorter
list.

