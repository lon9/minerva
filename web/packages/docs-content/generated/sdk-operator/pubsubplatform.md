# Package pubsubplatform

```go
import "github.com/lon9/minerva/sdk/go/pubsubplatform"
```

Package pubsubplatform wraps the generated PubSubPlatformAdminService gRPC
stub (pubsub-service-design.md 6 章) with a 1:1, UX-free client for Operators
and trusted system services, mirroring sdk/go/routingplatform. ListAllAccounts
is Operator-callable; SuspendAccount and ResumeAccount succeed only for a
credential that belongs to a registered trusted system service.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's PubSubPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a pubsubplatform.Client on top of an already-dialed
connection (operator.Client.Conn()). The connection must reach
PubSubPlatformAdminService through Traefik's internal entryPoint
(ForwardAuth-guarded), the same constraint as routingplatform.NewClient.

### `Client.ListAllAccounts`

```go
func (c *Client) ListAllAccounts(ctx context.Context, projectID string, suspendedOnly bool) iter.Seq2[*pubsubv1.PubSubAccount, error]
```

ListAllAccounts lazily iterates Pub/Sub Accounts across every Project.
An empty projectID means no Project filter; suspendedOnly restricts the list
to suspended Accounts.

### `Client.ResumeAccount`

```go
func (c *Client) ResumeAccount(ctx context.Context, projectID string) (*pubsubv1.PubSubAccount, error)
```

ResumeAccount lifts a suspension. Trusted system services only. Idempotent.

### `Client.SuspendAccount`

```go
func (c *Client) SuspendAccount(ctx context.Context, projectID, reason string) (*pubsubv1.PubSubAccount, error)
```

SuspendAccount suspends one Project's Pub/Sub Account. reason is required
and goes to the audit log. Trusted system services only. Idempotent.

