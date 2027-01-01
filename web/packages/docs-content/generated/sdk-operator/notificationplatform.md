# Package notificationplatform

```go
import "github.com/lon9/minerva/sdk/go/notificationplatform"
```

Package notificationplatform wraps the generated
NotificationPlatformAdminService gRPC stub (notification-service-design.md 7
章) with a 1:1, UX-free client for Operators, mirroring sdk/go/routingplatform.
Every RPC is Operator-or-trusted-system-service gated server side;
the minerva-operator CLI (cli-operator) is the only place the confirmation and
output judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's NotificationPlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a notificationplatform.Client on top of an already-dialed
connection (operator.Client.Conn(), which has auth/interceptor plumbing
already wired). The connection must reach NotificationPlatformAdminService
through Traefik's internal entryPoint (ForwardAuth-guarded), the same
constraint as routingplatform.NewClient.

### `Client.ListNotifications`

```go
func (c *Client) ListNotifications(ctx context.Context, filter ListNotificationsFilter) iter.Seq2[*notificationv1.Notification, error]
```

ListNotifications lazily iterates the notifications addressed to the calling
Operator, newest first, matching filter.

### `Client.MarkAsRead`

```go
func (c *Client) MarkAsRead(ctx context.Context, notificationID string) error
```

MarkAsRead marks one notification addressed to the calling Operator as read.

### `Client.SendNotification`

```go
func (c *Client) SendNotification(ctx context.Context, req *notificationv1.SendNotificationRequest) (string, error)
```

SendNotification authors and sends a notification to the audience named by
req's scope, returning the new notification's id.

### `Client.WatchNotifications`

```go
func (c *Client) WatchNotifications(ctx context.Context) iter.Seq2[*notificationv1.Notification, error]
```

WatchNotifications opens the WatchNotifications server stream and lazily
yields each notification as it arrives. It only delivers notifications that
occur after the stream starts. The server ends it without an error when the
token expires, so a long-running caller ranges again.

### `ListNotificationsFilter`

```go
type ListNotificationsFilter struct {
	UnreadOnly  bool
	MinSeverity notificationv1.Severity
}
```

ListNotificationsFilter holds ListNotifications' optional filters. The zero
value means "unfiltered", matching ListNotificationsRequest's own semantics.

