# Package pubsub

```go
import "github.com/lon9/minerva/sdk/go/pubsub"
```

Package pubsub wraps the generated PubSubService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/pubsub) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.PubSub field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a pubsub.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CreateSubscription`

```go
func (c *Client) CreateSubscription(ctx context.Context, req *pubsubv1.CreateSubscriptionRequest) (*pubsubv1.Subscription, error)
```

CreateSubscription creates a Subscription on an ACTIVE Topic.

### `Client.CreateTopic`

```go
func (c *Client) CreateTopic(ctx context.Context, req *pubsubv1.CreateTopicRequest) (*pubsubv1.Topic, error)
```

CreateTopic creates a Topic in the Project. The returned Topic is PENDING
until the convergence loop has created its stream.

### `Client.DeleteSubscription`

```go
func (c *Client) DeleteSubscription(ctx context.Context, projectID, subscriptionID string) (*pubsubv1.Subscription, error)
```

DeleteSubscription deletes the Subscription.

### `Client.DeleteTopic`

```go
func (c *Client) DeleteTopic(ctx context.Context, projectID, topicID string) (*pubsubv1.Topic, error)
```

DeleteTopic deletes the Topic and its Subscriptions, discarding retained
messages.

### `Client.GetLimits`

```go
func (c *Client) GetLimits(ctx context.Context, projectID string) ([]*commonv1.ResourceLimit, error)
```

GetLimits returns the Project's Topic and Subscription count limits and how
many of each it has.

### `Client.GetSubscription`

```go
func (c *Client) GetSubscription(ctx context.Context, projectID, subscriptionID string) (*pubsubv1.Subscription, error)
```

GetSubscription returns the Subscription identified by subscriptionID.

### `Client.GetTopic`

```go
func (c *Client) GetTopic(ctx context.Context, projectID, topicID string) (*pubsubv1.Topic, error)
```

GetTopic returns the Topic identified by topicID.

### `Client.GetUsage`

```go
func (c *Client) GetUsage(ctx context.Context, projectID string) (*pubsubv1.GetUsageResponse, error)
```

GetUsage returns the Project's retained bytes/messages and open connections.

### `Client.IssueCredentials`

```go
func (c *Client) IssueCredentials(ctx context.Context, req *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error)
```

IssueCredentials signs a short-lived NATS user JWT for the caller's
NKey public key, limited to the one Topic (PUBLISHER) or Subscription
(SUBSCRIBER) named in req.

### `Client.ListSubscriptions`

```go
func (c *Client) ListSubscriptions(ctx context.Context, projectID, topicID string) iter.Seq2[*pubsubv1.Subscription, error]
```

ListSubscriptions lazily iterates the Project's Subscriptions. A non-empty
topicID narrows the listing to that Topic.

### `Client.ListTopics`

```go
func (c *Client) ListTopics(ctx context.Context, projectID string) iter.Seq2[*pubsubv1.Topic, error]
```

ListTopics lazily iterates the Project's Topics.

### `Client.PeekMessages`

```go
func (c *Client) PeekMessages(ctx context.Context, req *pubsubv1.PeekMessagesRequest) (*pubsubv1.PeekMessagesResponse, error)
```

PeekMessages reads retained messages of a Topic without consuming them.
With req.SubscriptionId and no StartSequence it shows what that Subscription
has not acknowledged yet.

### `Client.PublishMessage`

```go
func (c *Client) PublishMessage(ctx context.Context, projectID, topicID string, data []byte, headers map[string]string, opts ...PublishMessageOption) (uint64, error)
```

PublishMessage publishes one test message to an ACTIVE Topic without issuing
a credential and returns its sequence in the Topic's stream. Production
publishers connect to NATS with a PUBLISHER credential instead.

### `Client.RevokeCredentials`

```go
func (c *Client) RevokeCredentials(ctx context.Context, projectID, userPublicKey string) error
```

RevokeCredentials revokes every credential issued so far to userPublicKey.

### `Client.UpdateSubscription`

```go
func (c *Client) UpdateSubscription(ctx context.Context, req *pubsubv1.UpdateSubscriptionRequest) (*pubsubv1.Subscription, error)
```

UpdateSubscription changes the fields of req.Resource named in
req.UpdateMask (ack_wait_seconds, max_deliver; 0 selects the platform
default). name, topic_id and start_from are immutable; delivery progress is
kept. A non-empty req.Resource.Etag makes the call fail with Aborted when
the Subscription changed since that version was read.

### `Client.UpdateTopic`

```go
func (c *Client) UpdateTopic(ctx context.Context, req *pubsubv1.UpdateTopicRequest) (*pubsubv1.Topic, error)
```

UpdateTopic changes the fields of req.Resource named in req.UpdateMask
(retention_seconds, max_bytes, max_msg_bytes; 0 selects the platform
default); every other field keeps its current value. name is immutable.
Lowering a limit discards retained messages beyond it. A non-empty
req.Resource.Etag makes the call fail with Aborted when the Topic changed
since that version was read.

### `Client.WaitSubscription`

```go
func (c *Client) WaitSubscription(ctx context.Context, projectID, subscriptionID string, interval time.Duration) (*pubsubv1.Subscription, error)
```

WaitSubscription polls GetSubscription until the Subscription is settled or
blocked.

### `Client.WaitSubscriptionDeleted`

```go
func (c *Client) WaitSubscriptionDeleted(ctx context.Context, projectID, subscriptionID string, interval time.Duration) error
```

WaitSubscriptionDeleted waits until the Subscription is gone, and fails when
its deletion is blocked.

### `Client.WaitTopic`

```go
func (c *Client) WaitTopic(ctx context.Context, projectID, topicID string, interval time.Duration) (*pubsubv1.Topic, error)
```

WaitTopic polls GetTopic until the Topic is settled or blocked.

### `Client.WaitTopicDeleted`

```go
func (c *Client) WaitTopicDeleted(ctx context.Context, projectID, topicID string, interval time.Duration) error
```

WaitTopicDeleted waits until the Topic is gone, and fails when its deletion
is blocked.

### `PublishMessageOption`

```go
type PublishMessageOption func(*pubsubv1.PublishMessageRequest)
```

PublishMessageOption customises PublishMessage.

### `WithPublishRequestID`

```go
func WithPublishRequestID(id string) PublishMessageOption
```

WithPublishRequestID makes PublishMessage safe to retry: a repeat with the
same id on the same Topic within 2 minutes stores no second message (at most
128 characters).

