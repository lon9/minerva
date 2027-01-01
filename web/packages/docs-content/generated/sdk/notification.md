# Package notification

```go
import "github.com/lon9/minerva/sdk/go/notification"
```

Package notification wraps the generated NotificationService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful
methods plus List*/Watch* iteration hidden behind sdk/go/internal/paging
(List) and a hand-rolled streaming iterator (Watch). The minerva CLI
(cli/pkg/notification) is the only place that layer of judgment belongs.
It never talks to NotificationIngestService (internal-only, no CLI/SDK surface,
notification-service-design.md 3 章) or NotificationPlatformAdminService
(Operator or trusted system service, exposed via cli-operator instead).

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Notification field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a notification.Client on top of an already-dialed
connection (paas.Client.Conn(), which has auth/interceptor plumbing already
wired - design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CreateDestination`

```go
func (c *Client) CreateDestination(ctx context.Context, req *notificationv1.CreateDestinationRequest) (*notificationv1.Destination, error)
```

CreateDestination registers a Slack or Discord destination for a Project.

### `Client.DeleteDestination`

```go
func (c *Client) DeleteDestination(ctx context.Context, projectID, destinationID string) error
```

DeleteDestination removes a destination.

### `Client.GetDestination`

```go
func (c *Client) GetDestination(ctx context.Context, projectID, destinationID string) (*notificationv1.Destination, error)
```

GetDestination returns one destination.

### `Client.GetUnreadCount`

```go
func (c *Client) GetUnreadCount(ctx context.Context) (int64, error)
```

GetUnreadCount returns the calling principal's current unread count.

### `Client.ListDestinations`

```go
func (c *Client) ListDestinations(ctx context.Context, projectID string) ([]*notificationv1.Destination, error)
```

ListDestinations returns every destination of a Project (the set is small
and the RPC is not paged).

### `Client.ListNotifications`

```go
func (c *Client) ListNotifications(ctx context.Context, filter ListNotificationsFilter) iter.Seq2[*notificationv1.Notification, error]
```

ListNotifications lazily iterates every Notification visible to the calling
principal (ForwardAuth-derived, never a request field - design doc 2 章),
newest first, matching filter.

### `Client.MarkAllAsRead`

```go
func (c *Client) MarkAllAsRead(ctx context.Context) (int64, error)
```

MarkAllAsRead marks every unread notification read for the calling
principal, returning how many were marked (design doc 5 章's badge-update use
case).

### `Client.MarkAsRead`

```go
func (c *Client) MarkAsRead(ctx context.Context, notificationID string) error
```

MarkAsRead marks a single notification read for the calling principal.

### `Client.TestDestination`

```go
func (c *Client) TestDestination(ctx context.Context, projectID, destinationID string) (*notificationv1.TestDestinationResponse, error)
```

TestDestination sends one test message and reports what the destination
answered.

### `Client.UpdateDestination`

```go
func (c *Client) UpdateDestination(ctx context.Context, req *notificationv1.UpdateDestinationRequest) (*notificationv1.Destination, error)
```

UpdateDestination changes the fields req.UpdateMask names (name,
webhook_url, event_type_prefixes, min_severity, enabled), taking their new
values from req.Resource; the fields it leaves out stay as they are.

### `Client.WatchNotifications`

```go
func (c *Client) WatchNotifications(ctx context.Context) iter.Seq2[*notificationv1.Notification, error]
```

WatchNotifications opens a WatchNotifications server-stream and lazily
yields each Notification as it arrives (design doc 4 章's real-time
delivery). Unlike ListNotifications, it only delivers notifications
that occur after the stream starts (see notification.proto's
WatchNotificationsRequest doc). The server ends it without an error
when the token expires, so a long-running caller ranges again and uses
ListNotifications for what arrived in between.

### `ListNotificationsFilter`

```go
type ListNotificationsFilter struct {
	UnreadOnly bool
}
```

ListNotificationsFilter holds ListNotifications' optional filters
(notification-service-design.md 5 章). Zero-value means "unfiltered",
matching ListNotificationsRequest's own semantics.

