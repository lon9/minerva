# Package auditplatform

```go
import "github.com/lon9/minerva/sdk/go/auditplatform"
```

Package auditplatform wraps the generated AuditPlatformAdminService gRPC stub
with a 1:1, UX-free client for the Operator-facing platform audit log reads:
no output formatting, just proto-faithful methods. cli-operator is the only
place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's AuditPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds an auditplatform.Client on top of an already-dialed
connection (operator.Client.Conn()). The connection must reach the service
through Traefik's internal entryPoint, which sets the trusted-caller headers
the Operator guard depends on.

### `Client.GetPlatformAuditEvent`

```go
func (c *Client) GetPlatformAuditEvent(ctx context.Context, eventID string) (*auditv1.AuditEvent, error)
```

GetPlatformAuditEvent returns one platform audit event by id.

### `Client.ListArchiveBuckets`

```go
func (c *Client) ListArchiveBuckets(ctx context.Context) ([]*auditv1.ArchiveBucket, error)
```

ListArchiveBuckets names the Storage bucket each archiving Project writes
to, for automation that copies the archives off the cluster (ADR-0137).
The server does not page this list.

### `Client.ListPlatformAuditEvents`

```go
func (c *Client) ListPlatformAuditEvents(ctx context.Context, req *auditv1.ListPlatformAuditEventsRequest) iter.Seq2[*auditv1.AuditEvent, error]
```

ListPlatformAuditEvents lazily iterates the platform audit events matching
the filter in req, hiding the page tokens.

