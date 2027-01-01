# Package routingplatform

```go
import "github.com/lon9/minerva/sdk/go/routingplatform"
```

Package routingplatform wraps the generated RoutingPlatformAdminService gRPC
stub (routing-service-design.md 6 章) with a 1:1, UX-free client: no confirmation
prompts, no output formatting, just proto-faithful methods - mirrors
sdk/go/applicationplatform's shape, for the Routing Service's Operator-facing
abuse-handling RPC surface. cli-operator is the only place that layer of
judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's RoutingPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a routingplatform.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired).

The connection must reach RoutingPlatformAdminService
through Traefik's internal entryPoint (ForwardAuth-guarded,
deploy/helm/traefik/dynamic/routing-platform-routers.yml) - dialing
routing-admin's internal listener directly bypasses the ForwardAuth
middleware that sets the trusted-system-service claim headers the guard
depends on, and the RPCs will be rejected as unable to identify their
caller.

### `Client.BlockHostname`

```go
func (c *Client) BlockHostname(ctx context.Context, hostname, reason string) (*routingv1.BlockedHostname, error)
```

BlockHostname makes an exact hostname unclaimable. Idempotent. Domains that
already hold the hostname are not released.

### `Client.ForceReleaseCustomDomain`

```go
func (c *Client) ForceReleaseCustomDomain(ctx context.Context, domainID, reason string) (*routingv1.CustomDomain, error)
```

ForceReleaseCustomDomain deletes the domain's CRD and moves it to RELEASED.
reason is required; it goes to the audit log and the owning Project.
Idempotent: an already released domain is returned unchanged.

### `Client.ListAllCustomDomains`

```go
func (c *Client) ListAllCustomDomains(ctx context.Context, hostname, projectID string, state string) iter.Seq2[*routingv1.CustomDomain, error]
```

ListAllCustomDomains lazily iterates live custom domains across every
Project. Empty hostname/projectID and an empty state mean "no filter"; state
is one of PENDING_DNS, PROVISIONING, ACTIVE, DNS_MISCONFIGURED, FAILED,
EXPIRED, RELEASED, DELETING; hostname is an exact match on the normalized
form.

### `Client.ListBlockedHostnames`

```go
func (c *Client) ListBlockedHostnames(ctx context.Context) iter.Seq2[*routingv1.BlockedHostname, error]
```

ListBlockedHostnames lazily iterates the blocklist.

### `Client.UnblockHostname`

```go
func (c *Client) UnblockHostname(ctx context.Context, hostname string) error
```

UnblockHostname lifts a block.

