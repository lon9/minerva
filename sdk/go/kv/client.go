// Package kv wraps the generated KVService gRPC stub (docs/design/cli-sdk-design.md 8.2 章) with a
// 1:1, UX-free client: no confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI (cli/pkg/kv) is the
// only place that layer of judgment belongs.
package kv

import (
	"time"

	"google.golang.org/grpc"

	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

// Client is the design doc 8 章 paas.Client.KV field's type.
type Client struct {
	svc kvv1.KVServiceClient

	createAttempts int
	createBackoff  time.Duration
}

// Default CreateKVStore retry policy: the first workload created in an Environment returns
// UNAVAILABLE until the Orchestrator has created the Namespace, which normally takes a few seconds
// (same as Applications and Databases).
const (
	defaultCreateAttempts = 5
	defaultCreateBackoff  = time.Second
)

// Option customizes a Client.
type Option func(*Client)

// WithCreateRetry sets how many times CreateKVStore is attempted in total (attempts >= 1) and the
// fixed delay between attempts when the server answers UNAVAILABLE.
func WithCreateRetry(attempts int, backoff time.Duration) Option {
	return func(c *Client) {
		c.createAttempts = max(attempts, 1)
		c.createBackoff = backoff
	}
}

// NewClient builds a kv.Client on top of an already-dialed connection (paas.Client.Conn(), which
// has auth/interceptor plumbing already wired - design doc 3-4 章).
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client {
	c := &Client{
		svc:            kvv1.NewKVServiceClient(cc),
		createAttempts: defaultCreateAttempts,
		createBackoff:  defaultCreateBackoff,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}
