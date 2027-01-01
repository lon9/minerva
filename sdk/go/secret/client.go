// Package secret wraps the generated SecretService gRPC stub
// (docs/design/secret-service-design.md) with a 1:1 client. AccessSecretVersion
// additionally caches values in memory (docs/design/sdk-common-behavior.md
// section 10): by default for 60 seconds, so a rotation or a revoked
// permission takes up to that long to be seen. WithCacheTTL(0) turns it off.
package secret

import (
	"sync"
	"time"

	"google.golang.org/grpc"

	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

// DefaultCacheTTL is how long a value is served from memory.
const DefaultCacheTTL = 60 * time.Second

// Client is the type of paas.Client.Secret.
type Client struct {
	svc secretv1.SecretServiceClient
	ttl time.Duration
	now func() time.Time

	mu      sync.Mutex
	cache   map[cacheKey]cacheEntry
	sweeper *time.Timer
}

type cacheKey struct {
	projectID, name string
	version         int32
}

type cacheEntry struct {
	response *secretv1.AccessSecretVersionResponse
	expires  time.Time
}

// Option customizes a Client.
type Option func(*Client)

// WithCacheTTL sets how long AccessSecretVersion serves a value from memory;
// zero or less turns the cache off.
func WithCacheTTL(ttl time.Duration) Option {
	return func(c *Client) { c.ttl = ttl }
}

// WithClock replaces time.Now, for tests of cache expiry.
func WithClock(now func() time.Time) Option {
	return func(c *Client) { c.now = now }
}

// NewClient builds a Client on an already-dialed connection (paas.Client.Conn()).
//
// The cache ignores who read a value: use one Client per principal, or WithCacheTTL(0) when
// the credentials differ from call to call.
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client {
	c := &Client{svc: secretv1.NewSecretServiceClient(cc), ttl: DefaultCacheTTL, now: time.Now, cache: map[cacheKey]cacheEntry{}}
	for _, opt := range opts {
		opt(c)
	}
	return c
}
