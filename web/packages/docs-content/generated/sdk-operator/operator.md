# Package operator

```go
import "github.com/lon9/minerva/sdk/go/operator"
```

Package operator is the entry point for the Operator-facing Go SDK
(docs/design/operator-cli-sdk-design.md 8 章), the counterpart to sdk/go's
tenant-facing paas.Client. Kept as a separate facade rather than a field on
paas.Client so a tenant-facing caller can never accidentally acquire Operator
capabilities, and so the two connections' endpoints (public Gateway vs.
Traefik's internal, ForwardAuth-guarded entryPoint, ADR-0022) stay structurally
distinct.

## Types

### `Client`

```go
type Client struct {
	PlatformAdmin        *platformadmin.Client
	ProjectPlatform      *projectplatform.Client
	ApplicationPlatform  *applicationplatform.Client
	RoutingPlatform      *routingplatform.Client
	NotificationPlatform *notificationplatform.Client
	PubSubPlatform       *pubsubplatform.Client
	MeteringPlatform     *meteringplatform.Client
	DatabasePlatform     *databaseplatform.Client
	FunctionPlatform     *functionplatform.Client
	OrganizationPlatform *organizationplatform.Client
	StoragePlatform      *storageplatform.Client
	AIPlatform           *aiplatform.Client
	AuditPlatform        *auditplatform.Client
	// Has unexported fields.
}
```

Client is the entry point for the Operator-facing Go SDK. Future
Operator-facing services (e.g. quotas/billing policy, ADR-0017's
Consequences) add one field here without touching this type's existing
fields, mirroring paas.Client's own extensibility pattern.

### `NewClient`

```go
func NewClient(ctx context.Context, opts ...Option) (*Client, error)
```

NewClient dials Traefik's internal entryPoint and returns a Client ready for
service wrapper packages under sdk/go/... to build generated stub clients on
top of.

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
packages to build generated stub clients on top of. Not meant for direct use
by CLI/SDK consumers.

### `Option`

```go
type Option func(*config)
```

Option configures a Client via the functional options pattern.

### `WithEndpoint`

```go
func WithEndpoint(internalEntryPointHost string) Option
```

WithEndpoint sets the Traefik internal-entryPoint host the Client dials
(docs/design/operator-cli-sdk-design.md 5 章). This must be the ForwardAuth-
guarded internal route, never the public Gateway - IamPlatformAdminService
cannot identify its caller over any other path (ADR-0022 Decision 2/3).

### `WithStaticToken`

```go
func WithStaticToken(token string) Option
```

WithStaticToken pins a fixed bearer token for every RPC, bypassing the
credential resolver entirely. A stopgap for tests/simple scripts.

### `WithTokenSource`

```go
func WithTokenSource(ts TokenSource) Option
```

WithTokenSource wires a Client to resolve (and refresh) its bearer token per
call via ts, e.g. an *auth.Resolver. Takes priority over WithStaticToken if
both are given.

### `TokenSource`

```go
type TokenSource = dial.TokenSource
```

TokenSource resolves a valid bearer access token on demand. *auth.Resolver
(sdk/go/auth) satisfies this; it is the exact same credential machinery the
tenant CLI/SDK uses (docs/design/operator-cli-sdk-design.md 4 章 - Operators
are just Users, ADR-0017 Decision 3).

