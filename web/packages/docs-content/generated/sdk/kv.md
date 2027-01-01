# Package kv

```go
import "github.com/lon9/minerva/sdk/go/kv"
```

Package kv wraps the generated KVService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/kv) is the only place that layer of judgment belongs.

## Functions

### `ResourceStatus`

```go
func ResourceStatus(k *kvv1.KVStore) *commonv1.ResourceStatus
```

ResourceStatus returns the KVStore's status as the common ResourceStatus,
so the one terminal-state rule in sdk/go/status (ADR-0136) applies to it.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.KV field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client
```

NewClient builds a kv.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired -
design doc 3-4 章).

### `Client.CreateKVStore`

```go
func (c *Client) CreateKVStore(ctx context.Context, req *kvv1.CreateKVStoreRequest) (*kvv1.KVStore, error)
```

CreateKVStore creates a KVStore in the Environment named by req. It retries
while the server answers UNAVAILABLE (the Environment's Namespace is not
there yet) up to the configured attempts, then returns the last error.
Provisioning continues after it returns: follow it with GetKVStore or
WaitKVStore.

### `Client.DeleteKVStore`

```go
func (c *Client) DeleteKVStore(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.DeleteKVStoreResponse, error)
```

DeleteKVStore permanently deletes the KVStore. The response names the
ConfigRevisions whose kv_refs pointed at it.

### `Client.GetConnectionInfo`

```go
func (c *Client) GetConnectionInfo(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.ConnectionInfo, error)
```

GetConnectionInfo returns how to reach the KVStore, without the password.

### `Client.GetKVStore`

```go
func (c *Client) GetKVStore(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.KVStore, error)
```

GetKVStore returns the KVStore identified by kvID.

### `Client.ListKVStores`

```go
func (c *Client) ListKVStores(ctx context.Context, projectID, environmentID string) iter.Seq2[*kvv1.KVStore, error]
```

ListKVStores lazily iterates every KVStore in the Environment.

### `Client.ReadKVCredentials`

```go
func (c *Client) ReadKVCredentials(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.KVCredentials, error)
```

ReadKVCredentials returns the app user's password in plaintext. Every call
is audited server-side.

### `Client.RotateKVCredentials`

```go
func (c *Client) RotateKVCredentials(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.RotateKVCredentialsResponse, error)
```

RotateKVCredentials replaces the password and restarts the KVStore, which
drops its contents. The response names the ConfigRevisions that reference
it.

### `Client.StartKVStore`

```go
func (c *Client) StartKVStore(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.KVStore, error)
```

StartKVStore resumes a stopped KVStore, empty.

### `Client.StopKVStore`

```go
func (c *Client) StopKVStore(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.KVStore, error)
```

StopKVStore stops the KVStore. Nothing is persisted, so its contents are
lost.

### `Client.UpdateKVStore`

```go
func (c *Client) UpdateKVStore(ctx context.Context, req *kvv1.UpdateKVStoreRequest) (*kvv1.KVStore, error)
```

UpdateKVStore changes only the fields named in req.UpdateMask, taken from
req.Resource. A plan change recreates the Pod, which drops the contents.

### `Client.WaitKVStore`

```go
func (c *Client) WaitKVStore(ctx context.Context, projectID, environmentID, kvID string, interval time.Duration) (*kvv1.KVStore, error)
```

WaitKVStore polls the KVStore every interval (a default when not positive)
until it is settled (AVAILABLE, FAILED, STOPPED or DELETED) and returns it.
A FAILED KVStore is returned without an error; the caller decides what that
means. It stops with ctx's error if ctx ends first.

### `Client.WaitKVStoreDeleted`

```go
func (c *Client) WaitKVStoreDeleted(ctx context.Context, projectID, environmentID, kvID string, interval time.Duration) error
```

WaitKVStoreDeleted waits until the KVStore is gone, and fails when its
deletion is blocked.

### `Option`

```go
type Option func(*Client)
```

Option customizes a Client.

### `WithCreateRetry`

```go
func WithCreateRetry(attempts int, backoff time.Duration) Option
```

WithCreateRetry sets how many times CreateKVStore is attempted in total
(attempts >= 1) and the fixed delay between attempts when the server answers
UNAVAILABLE.

