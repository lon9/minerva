# Package meteringplatform

```go
import "github.com/lon9/minerva/sdk/go/meteringplatform"
```

Package meteringplatform wraps the generated MeteringPlatformAdminService
gRPC stub (ADR-0123, metering-service-design.md 6.2) with a 1:1,
UX-free client: no output formatting, just proto-faithful methods - mirrors
sdk/go/routingplatform's shape, for Metering's Operator-facing usage reads.
cli-operator is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's MeteringPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a meteringplatform.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired).

The connection must reach MeteringPlatformAdminService through Traefik's
internal entryPoint (ForwardAuth-guarded). Dialing metering-admin's
internal listener directly bypasses the ForwardAuth middleware that sets the
trusted-caller headers the is_operator guard depends on, so the RPCs will be
rejected as unable to identify their caller.

### `Client.ExportUsage`

```go
func (c *Client) ExportUsage(ctx context.Context, start, end time.Time, granularity meteringv1.Granularity, organizationID, projectID, reason string) iter.Seq2[*meteringv1.UsageRecord, error]
```

ExportUsage opens the ExportUsage server-stream and lazily yields every
usage record over [start, end). reason is required; it is written to the
audit log because the export reads every tenant's rows. Ranging stops the
stream by breaking out of the loop or cancelling ctx.

### `Client.GetCollectorStatus`

```go
func (c *Client) GetCollectorStatus(ctx context.Context) (*meteringv1.GetCollectorStatusResponse, error)
```

GetCollectorStatus reports the usage collection health per source over the
last 7 days: last good period and lag, failing periods, and gap counts.

### `Client.GetOrganizationUsage`

```go
func (c *Client) GetOrganizationUsage(ctx context.Context, organizationID string, start, end time.Time, meters []string) (*meteringv1.GetOrganizationUsageResponse, error)
```

GetOrganizationUsage returns one Organization's per-meter totals over
[start, end), with a per-Project breakdown. An empty meters list means every
meter. The window is rounded to UTC day boundaries by the server.

### `Client.ListUsageAcrossProjects`

```go
func (c *Client) ListUsageAcrossProjects(ctx context.Context, meter string, start, end time.Time) iter.Seq2[*meteringv1.ProjectMeterUsage, error]
```

ListUsageAcrossProjects lazily iterates every Project's usage of one meter
over [start, end), highest usage first.

