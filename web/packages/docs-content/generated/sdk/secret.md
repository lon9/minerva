# Package secret

```go
import "github.com/lon9/minerva/sdk/go/secret"
```

Package secret wraps the generated SecretService gRPC stub
(docs/design/secret-service-design.md) with a 1:1 client. AccessSecretVersion
additionally caches values in memory (docs/design/sdk-common-behavior.md section
10): by default for 60 seconds, so a rotation or a revoked permission takes up
to that long to be seen. WithCacheTTL(0) turns it off.

## Constants

```go
const DefaultCacheTTL = 60 * time.Second
```

DefaultCacheTTL is how long a value is served from memory.

## Types

### `Client`

```go
type Client struct {
	// Has unexported fields.
}
```

Client is the type of paas.Client.Secret.

### `NewClient`

```go
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client
```

NewClient builds a Client on an already-dialed connection
(paas.Client.Conn()).

The cache ignores who read a value: use one Client per principal,
or WithCacheTTL(0) when the credentials differ from call to call.

### `Client.AccessSecretVersion`

```go
func (c *Client) AccessSecretVersion(ctx context.Context, projectID, name string, version int32) (*secretv1.AccessSecretVersionResponse, error)
```

AccessSecretVersion returns the value of the secret called name; version
0 is the highest enabled one. The result may come from the cache (see the
package documentation). It is the caller's own copy.

### `Client.AddSecretVersion`

```go
func (c *Client) AddSecretVersion(ctx context.Context, projectID, secretID string, data []byte) (*secretv1.SecretVersion, error)
```

AddSecretVersion stores a new value. It is not idempotent, so it is never
retried here: after an ambiguous failure, check ListSecretVersions.

### `Client.CreateSecret`

```go
func (c *Client) CreateSecret(ctx context.Context, req *secretv1.CreateSecretRequest) (*secretv1.Secret, error)
```

CreateSecret creates an empty secret; add its value with AddSecretVersion.

### `Client.DeleteSecret`

```go
func (c *Client) DeleteSecret(ctx context.Context, projectID, secretID string) (*secretv1.Secret, error)
```

DeleteSecret soft-deletes a secret; it can be restored until its purge_time.

### `Client.DestroySecretVersion`

```go
func (c *Client) DestroySecretVersion(ctx context.Context, projectID, secretID string, version int32) (*secretv1.SecretVersion, error)
```

DestroySecretVersion erases a version's value permanently.

### `Client.DisableSecretVersion`

```go
func (c *Client) DisableSecretVersion(ctx context.Context, projectID, secretID string, version int32) (*secretv1.SecretVersion, error)
```

DisableSecretVersion stops a version from being read.

### `Client.EnableSecretVersion`

```go
func (c *Client) EnableSecretVersion(ctx context.Context, projectID, secretID string, version int32) (*secretv1.SecretVersion, error)
```

EnableSecretVersion enables a disabled version.

### `Client.GetSecret`

```go
func (c *Client) GetSecret(ctx context.Context, projectID, secretID string) (*secretv1.Secret, error)
```

GetSecret returns a secret's metadata, never a value.

### `Client.ListSecretVersions`

```go
func (c *Client) ListSecretVersions(ctx context.Context, projectID, secretID string) iter.Seq2[*secretv1.SecretVersion, error]
```

ListSecretVersions lazily iterates a secret's versions, newest first.

### `Client.ListSecrets`

```go
func (c *Client) ListSecrets(ctx context.Context, req *secretv1.ListSecretsRequest) iter.Seq2[*secretv1.Secret, error]
```

ListSecrets lazily iterates the secrets matching req, whose PageToken is
managed here.

### `Client.RestoreSecret`

```go
func (c *Client) RestoreSecret(ctx context.Context, projectID, secretID string) (*secretv1.Secret, error)
```

RestoreSecret brings a deleted secret back.

### `Client.UpdateSecret`

```go
func (c *Client) UpdateSecret(ctx context.Context, req *secretv1.UpdateSecretRequest) (*secretv1.Secret, error)
```

UpdateSecret changes only the fields named in req.UpdateMask.

### `Option`

```go
type Option func(*Client)
```

Option customizes a Client.

### `WithCacheTTL`

```go
func WithCacheTTL(ttl time.Duration) Option
```

WithCacheTTL sets how long AccessSecretVersion serves a value from memory;
zero or less turns the cache off.

### `WithClock`

```go
func WithClock(now func() time.Time) Option
```

WithClock replaces time.Now, for tests of cache expiry.

