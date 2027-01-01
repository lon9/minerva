# Package organization

```go
import "github.com/lon9/minerva/sdk/go/organization"
```

Package organization wraps the generated OrganizationService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/organization) is the only place that layer of judgment belongs.
It never talks to OrganizationPlatformAdminService (internal-only, no CLI/SDK
surface, organization-service-design.md 3 章's Phase 3 RPCs).

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Organization field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds an organization.Client on top of an already-dialed
connection (paas.Client.Conn(), which has auth/interceptor plumbing already
wired - design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.AddMember`

```go
func (c *Client) AddMember(ctx context.Context, organizationID, principalID, role string) (*organizationv1.OrganizationMember, error)
```

AddMember adds principalID to organizationID with the given role ("owner" or
"member").

### `Client.CreateOrganization`

```go
func (c *Client) CreateOrganization(ctx context.Context, name string, opts ...CreateOption) (*organizationv1.Organization, error)
```

CreateOrganization creates an Organization named name. The caller becomes
its first member with role "owner".

### `Client.GetOrganization`

```go
func (c *Client) GetOrganization(ctx context.Context, organizationID string) (*organizationv1.Organization, error)
```

GetOrganization returns the Organization identified by organizationID.

### `Client.ListMembers`

```go
func (c *Client) ListMembers(ctx context.Context, organizationID string) iter.Seq2[*organizationv1.OrganizationMember, error]
```

ListMembers lazily iterates every member of organizationID.

### `Client.ListOrganizations`

```go
func (c *Client) ListOrganizations(ctx context.Context) iter.Seq2[*organizationv1.Organization, error]
```

ListOrganizations lazily iterates every Organization the caller is a member
of (organization.proto's ListOrganizationsRequest doc).

### `Client.RemoveMember`

```go
func (c *Client) RemoveMember(ctx context.Context, organizationID, principalID string) error
```

RemoveMember removes principalID from organizationID.

### `CreateOption`

```go
type CreateOption func(*organizationv1.CreateOrganizationRequest)
```

CreateOption sets an optional field of CreateOrganization.

### `WithRequestID`

```go
func WithRequestID(id string) CreateOption
```

WithRequestID makes the create safe to retry: a repeat with the same id
returns the Organization the first call created.

