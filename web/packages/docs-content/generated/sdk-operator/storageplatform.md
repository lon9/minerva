# Package storageplatform

```go
import "github.com/lon9/minerva/sdk/go/storageplatform"
```

Package storageplatform wraps the generated StoragePlatformAdminService gRPC
stub (ADR-0092) with a 1:1, UX-free client for the trusted-system-service-only
internal-bucket and tenant-bucket read-credential RPCs. Operators reach it
through operator.Client; cli-operator owns how commands present it.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is operator.Client's StoragePlatform field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a storageplatform.Client on top of an already-dialed
connection (operator.Client.Conn()). The connection must reach
StoragePlatformAdminService through Traefik's internal entryPoint
(ForwardAuth-guarded).

### `Client.EnsureSystemBucket`

```go
func (c *Client) EnsureSystemBucket(ctx context.Context, purpose string, versioningEnabled bool) (string, error)
```

EnsureSystemBucket creates the caller's internal bucket for purpose if it
does not exist and returns its physical name (sys-<service>-<purpose>).
Idempotent. Versioning cannot be turned off once enabled (ADR-0065).

### `Client.ExpireSystemBucketPrefix`

```go
func (c *Client) ExpireSystemBucketPrefix(ctx context.Context, purpose, prefix string, expireAfterDays int32) error
```

ExpireSystemBucketPrefix adds a lifecycle rule that deletes objects under
prefix (which must end in "/") after expireAfterDays days. Idempotent.

### `Client.GetBucketReadCredentials`

```go
func (c *Client) GetBucketReadCredentials(ctx context.Context, projectID, bucketName string) (*storagev1.GetStorageCredentialsResponse, error)
```

GetBucketReadCredentials returns short-lived read-only credentials
for one tenant bucket, named by its logical name (ADR-0137). Only the
platform-automation service group may call it. The response contains a
secret access key: handle it as a secret.

### `Client.GetSystemBucketCredentials`

```go
func (c *Client) GetSystemBucketCredentials(ctx context.Context, purpose string, accesses ...storagev1.DataAccess) (*storagev1.GetStorageCredentialsResponse, error)
```

GetSystemBucketCredentials returns short-lived credentials scoped to the
caller's own bucket for purpose, limited to accesses. The response contains
a secret access key: handle it as a secret.

