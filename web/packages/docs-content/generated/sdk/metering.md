# Package metering

```go
import "github.com/lon9/minerva/sdk/go/metering"
```

Package metering wraps the generated MeteringService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章, metering-service-design.md 6.1) with a
UX-free client: no output formatting, no unit conversion and no defaults beyond
what the server applies. Quantities stay in the base unit the server returns;
the minerva CLI (cli/pkg/metering) is where display conversion belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Metering field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a metering.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.GetOrganizationProjectUsage`

```go
func (c *Client) GetOrganizationProjectUsage(ctx context.Context, organizationID string, q UsageQuery) (*meteringv1.GetProjectUsageResponse, error)
```

GetOrganizationProjectUsage returns a Project's usage to an owner of
organizationID. Unlike GetProjectUsage it still works after the Project has
been deleted, and returns only the rows recorded under that Organization.

### `Client.GetProjectUsage`

```go
func (c *Client) GetProjectUsage(ctx context.Context, q UsageQuery) (*meteringv1.GetProjectUsageResponse, error)
```

GetProjectUsage returns the Project's metered usage as time series in base
units. Quantities are decimal strings and points with Complete=false are
missing data for part of their period.

### `Client.ListMeters`

```go
func (c *Client) ListMeters(ctx context.Context, projectID string) ([]*meteringv1.Meter, error)
```

ListMeters returns the meters usage is recorded for, with each one's base
unit. The Project is only the authorization target.

### `UsageQuery`

```go
type UsageQuery struct {
	ProjectID string
	// Start and End bound the period [Start, End); the server rounds them to
	// Granularity's UTC boundaries.
	Start, End  time.Time
	Granularity meteringv1.Granularity
	// Meters narrows to these meters; empty means all.
	Meters []string
	// GroupBy splits each meter by the service that produced it when SERVICE.
	GroupBy meteringv1.GroupBy
	// Services narrows to these services; empty means all.
	Services []string
}
```

UsageQuery holds GetProjectUsage's inputs. Zero values mean "let the server
choose", matching GetProjectUsageRequest's own semantics; the server also
enforces the per-granularity range limits.

