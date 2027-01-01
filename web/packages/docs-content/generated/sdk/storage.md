# Package storage

```go
import "github.com/lon9/minerva/sdk/go/storage"
```

Package storage wraps the generated StorageService gRPC stub
(docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client:
no confirmation prompts, no output formatting, just proto-faithful methods
plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
(cli/pkg/storage) is the only place that layer of judgment belongs.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the design doc 8 章 paas.Client.Storage field's type.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface) *Client
```

NewClient builds a storage.Client on top of an already-dialed connection
(paas.Client.Conn(), which has auth/interceptor plumbing already wired
- design doc 3-4 章). Callers never construct the generated stub client
themselves.

### `Client.CreateBucket`

```go
func (c *Client) CreateBucket(ctx context.Context, req *storagev1.CreateBucketRequest) (*storagev1.Bucket, error)
```

CreateBucket creates a Bucket in the Project named by req.

### `Client.DeleteBucket`

```go
func (c *Client) DeleteBucket(ctx context.Context, projectID, name string) (*storagev1.Bucket, error)
```

DeleteBucket requests soft deletion of the Bucket; it is purged after the
grace period unless RestoreBucket cancels it first.

### `Client.GetBucket`

```go
func (c *Client) GetBucket(ctx context.Context, projectID, name string) (*storagev1.Bucket, error)
```

GetBucket returns the Bucket named name in the Project.

### `Client.GetLimits`

```go
func (c *Client) GetLimits(ctx context.Context, projectID string) ([]*commonv1.ResourceLimit, error)
```

GetLimits returns the Project's Bucket count limit and how many Buckets it
has.

### `Client.GetObject`

```go
func (c *Client) GetObject(ctx context.Context, projectID, bucketName, key string) (*storagev1.GetObjectResponse, error)
```

GetObject reads a small object; its content is Text when it is valid UTF-8
and Data otherwise.

### `Client.GetStorageCredentials`

```go
func (c *Client) GetStorageCredentials(ctx context.Context, projectID, bucketName string, accesses ...storagev1.DataAccess) (*storagev1.GetStorageCredentialsResponse, error)
```

GetStorageCredentials issues temporary S3 credentials limited to the named
Bucket and the requested accesses. The secret in the response is never
logged by the SDK; callers own its handling.

### `Client.ListBuckets`

```go
func (c *Client) ListBuckets(ctx context.Context, projectID string) iter.Seq2[*storagev1.Bucket, error]
```

ListBuckets lazily iterates every Bucket in the Project.

### `Client.ListObjects`

```go
func (c *Client) ListObjects(ctx context.Context, projectID, bucketName, prefix string) iter.Seq2[*storagev1.ObjectInfo, error]
```

ListObjects lazily iterates the Bucket's objects whose key starts with
prefix.

### `Client.PutObject`

```go
func (c *Client) PutObject(ctx context.Context, req *storagev1.PutObjectRequest) (*storagev1.ObjectInfo, error)
```

PutObject writes a small object (at most 256 KiB); use GetStorageCredentials
and an S3 client for anything larger.

### `Client.RestoreBucket`

```go
func (c *Client) RestoreBucket(ctx context.Context, projectID, name string) (*storagev1.Bucket, error)
```

RestoreBucket cancels a pending deletion of the Bucket.

### `Client.UpdateBucket`

```go
func (c *Client) UpdateBucket(ctx context.Context, req *storagev1.UpdateBucketRequest) (*storagev1.Bucket, error)
```

UpdateBucket changes the labels of the Bucket named by req.Name; labels is
the only updatable path and replaces the whole label set.

### `Client.WaitBucket`

```go
func (c *Client) WaitBucket(ctx context.Context, projectID, name string, interval time.Duration) (*storagev1.Bucket, error)
```

WaitBucket polls GetBucket until the Bucket is settled or blocked.

