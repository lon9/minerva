# Package applicationplatform

```go
import "github.com/lon9/minerva/sdk/go/applicationplatform"
```

Package applicationplatform wraps the generated ApplicationPlatformAdminService
gRPC stub (ADR-0082 Decision 4) with a 1:1, UX-free client: no output
formatting, just proto-faithful methods - mirrors sdk/go/projectplatform's
shape, for Application Service's Operator-facing RPC surface. cli-operator is
the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's ApplicationPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds an applicationplatform.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired).

The connection must reach ApplicationPlatformAdminService
through Traefik's internal entryPoint (ForwardAuth-guarded,
deploy/helm/traefik/dynamic/application-platform-routers.yml) - dialing
application-admin's internal listener directly bypasses the ForwardAuth
middleware that sets the X-Minerva-Principal-* headers the Operator guard
depends on, and the RPC will be rejected as unable to identify its caller.

### `Client.ListOrphanedResources`

```go
func (c *Client) ListOrphanedResources(ctx context.Context) (*applicationv1.ListOrphanedResourcesResponse, error)
```

ListOrphanedResources runs Application Service's orphan check and returns
the CRDs whose Project or Environment no longer exists (or is deleted)
in Project Service, with complete per-kind totals (ADR-0082 Decision 4).
The check runs fresh on every call across every workload cluster, so it can
take a while. The list is capped server-side; Truncated says when it was,
and the totals stay complete. A failed check is an error, never an empty
list. It only reports: nothing is deleted.

