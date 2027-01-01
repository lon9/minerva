# Package paas

```go
import "github.com/lon9/minerva/sdk/go"
```

Package paas is the Go SDK for the minerva PaaS control plane
(docs/design/cli-sdk-design.md 8 章). It wraps the generated gRPC stubs under
proto/paas/**/*.pb.go with authentication and connection handling; the minerva
CLI (cli/cmd/minerva) is built entirely on top of this package.

This package (and everything under sdk/go/...) must depend only on
proto/paas/**/*.pb.go, never on services/... or pkg/..., so it can later
be split into its own Go module without an import rewrite (design doc 2 章).
sdk/go/importconstraint_test.go enforces this mechanically.

## Types

### `Client`

```go
type Client struct {
	Application  *application.Client
	Audit        *audit.Client
	Build        *build.Client
	Config       *configclient.Client
	Database     *database.Client
	KV           *kv.Client
	Function     *function.Client
	IAM          *iam.Client
	AI           *ai.Client
	Metering     *metering.Client
	Notification *notification.Client
	Organization *organization.Client
	Project      *project.Client
	PubSub       *pubsub.Client
	Registry     *registry.Client
	Release      *release.Client
	Routing      *routing.Client
	Secret       *secret.Client
	Storage      *storage.Client
	WorkloadObs  *workloadobs.Client
	Workspace    *workspace.Client
	// Has unexported fields.
}
```

Client is the entry point for the minerva Go SDK (design doc 8 章). Future
services add one field here (design doc 8.2 章) without touching this type's
existing fields.

### `NewClient`

```go
func NewClient(ctx context.Context, opts ...Option) (*Client, error)
```

NewClient dials the Gateway and returns a Client ready for service wrapper
packages under sdk/go/... to build generated stub clients on top of.

### `Client.Close`

```go
func (c *Client) Close() error
```

Close releases the underlying gRPC connection.

### `Client.Conn`

```go
func (c *Client) Conn() *grpc.ClientConn
```

Conn exposes the underlying gRPC connection for sdk/go/... service wrapper
packages (e.g. the Phase 3 sdk/go/iam package) to build generated stub
clients on top of. Not meant for direct use by CLI/SDK consumers.

### `Option`

```go
type Option func(*config)
```

Option configures a Client via the functional options pattern (design doc 8
章).

### `WithEndpoint`

```go
func WithEndpoint(gatewayHost string) Option
```

WithEndpoint sets the Gateway host the Client dials (design doc 3 章).
Required unless dial options already supply a working target (as tests do
via withDialOptions + a bufconn dialer).

### `WithStaticToken`

```go
func WithStaticToken(token string) Option
```

WithStaticToken pins a fixed bearer token for every RPC, bypassing
the credential resolver entirely. This is a stopgap for Phase 1 only,
to validate connection/interceptor plumbing before real auth (Phase 2,
WithProfile/WithServiceAccountKey) lands.

### `WithTokenSource`

```go
func WithTokenSource(ts TokenSource) Option
```

WithTokenSource wires a Client to resolve (and refresh) its bearer token per
call via ts, e.g. an *auth.Resolver (design doc 4 章). Takes priority over
WithStaticToken if both are given.

### `TokenSource`

```go
type TokenSource = dial.TokenSource
```

TokenSource resolves a valid bearer access token on demand. *auth.Resolver
(sdk/go/auth, design doc 4 章) satisfies this; WithTokenSource is how a
Client is wired to it.

