# Package organizationplatform

```go
import "github.com/lon9/minerva/sdk/go/organizationplatform"
```

Package organizationplatform wraps the generated
OrganizationPlatformAdminService gRPC stub (organization-service-design.md 3.2章)
with a 1:1, UX-free client for the trusted-system-service-only RPC surface.
Operators reach it through operator.Client; cli-operator owns the judgment about
how commands present it.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's OrganizationPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds an organizationplatform.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired). The connection must reach OrganizationPlatformAdminService
through Traefik's internal entryPoint (ForwardAuth-guarded).

### `Client.CheckMembership`

```go
func (c *Client) CheckMembership(ctx context.Context, organizationID, principalID string) (isMember bool, role string, err error)
```

CheckMembership reports whether principalID is a member of organizationID
and, if so, its role ("owner" or "member"; empty for a non-member).

### `Client.EnsurePlatformOrganizationMembership`

```go
func (c *Client) EnsurePlatformOrganizationMembership(ctx context.Context, principalID string) error
```

EnsurePlatformOrganizationMembership adds principalID as an owner of the
fixed platform Organization. Idempotent; used by the bootstrap Operator's
login path only.

### `Client.ListMemberPrincipalIDs`

```go
func (c *Client) ListMemberPrincipalIDs(ctx context.Context, organizationID string) iter.Seq2[string, error]
```

ListMemberPrincipalIDs lazily iterates the principal IDs of organizationID's
members.

### `Client.ListOrganizationIDsForPrincipal`

```go
func (c *Client) ListOrganizationIDsForPrincipal(ctx context.Context, principalID string) ([]string, error)
```

ListOrganizationIDsForPrincipal returns the Organizations principalID
belongs to.

