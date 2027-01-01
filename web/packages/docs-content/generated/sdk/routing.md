# Package routing

```go
import "github.com/lon9/minerva/sdk/go/routing"
```

Package routing wraps the generated RoutingService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/domain) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Routing field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a routing.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CreateCustomDomain`

```go
func (c *Client) CreateCustomDomain(ctx context.Context, req *routingv1.CreateCustomDomainRequest) (*routingv1.CustomDomain, error)
```

CreateCustomDomain claims a hostname for a web Application or a Function
(set one of the request's application_id and function_id). The returned
domain is PENDING_DNS and lists the DNS records its owner must publish.

### `Client.DeleteCustomDomain`

```go
func (c *Client) DeleteCustomDomain(ctx context.Context, projectID, domainID string) (*routingv1.CustomDomain, error)
```

DeleteCustomDomain deletes the domain and stops serving it.

### `Client.GetCustomDomain`

```go
func (c *Client) GetCustomDomain(ctx context.Context, projectID, domainID string) (*routingv1.CustomDomain, error)
```

GetCustomDomain returns the custom domain identified by domainID.

### `Client.GetLimits`

```go
func (c *Client) GetLimits(ctx context.Context, projectID string) ([]*commonv1.ResourceLimit, error)
```

GetLimits returns the Project's custom domain count limit and how many it
has.

### `Client.ListCustomDomains`

```go
func (c *Client) ListCustomDomains(ctx context.Context, projectID string, filter DomainFilter) iter.Seq2[*routingv1.CustomDomain, error]
```

ListCustomDomains lazily iterates the Project's custom domains, narrowed by
filter.

### `Client.UpdateCustomDomain`

```go
func (c *Client) UpdateCustomDomain(ctx context.Context, req *routingv1.UpdateCustomDomainRequest) (*routingv1.CustomDomain, error)
```

UpdateCustomDomain changes the labels of the custom domain named by
req.DomainId; labels is the only updatable path and replaces the whole set.

### `Client.VerifyCustomDomain`

```go
func (c *Client) VerifyCustomDomain(ctx context.Context, projectID, domainID string) (*routingv1.CustomDomain, error)
```

VerifyCustomDomain re-checks the domain's DNS records now instead of waiting
for the next scheduled check.

### `Client.WaitCustomDomain`

```go
func (c *Client) WaitCustomDomain(ctx context.Context, projectID, domainID string, interval time.Duration) (*routingv1.CustomDomain, error)
```

WaitCustomDomain polls GetCustomDomain until the domain is settled. It stays
in progress (PendingDNS) until the owner publishes the DNS records.

### `DomainFilter`

```go
type DomainFilter struct {
	EnvironmentID string
	ApplicationID string
	FunctionID    string
	Hostname      string
}
```

DomainFilter narrows ListCustomDomains. Empty fields do not filter;
ApplicationID and FunctionID cannot be combined. Hostname is matched
case-insensitively and finds the one live domain holding it.

