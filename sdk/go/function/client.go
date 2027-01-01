// Package function wraps the generated FunctionService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
// (cli/pkg/function) is the only place that layer of judgment belongs. It
// never talks to FunctionPlatformService (internal-only, no CLI/SDK surface).
package function

import (
	"time"

	"google.golang.org/grpc"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

// Client is the design doc 8 章 paas.Client.Function field's type.
type Client struct {
	svc functionv1.FunctionServiceClient

	createAttempts int
	createBackoff  time.Duration
}

// Default CreateFunction retry policy: the first workload created in an
// Environment returns UNAVAILABLE until the Orchestrator has created the
// Namespace, which normally takes a few seconds (same as Applications).
const (
	defaultCreateAttempts = 5
	defaultCreateBackoff  = time.Second
)

// Option customizes a Client.
type Option func(*Client)

// WithCreateRetry sets how many times CreateFunction is attempted in total
// (attempts >= 1) and the fixed delay between attempts when the server answers
// UNAVAILABLE.
func WithCreateRetry(attempts int, backoff time.Duration) Option {
	return func(c *Client) {
		c.createAttempts = max(attempts, 1)
		c.createBackoff = backoff
	}
}

// NewClient builds a function.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client {
	c := &Client{
		svc:            functionv1.NewFunctionServiceClient(cc),
		createAttempts: defaultCreateAttempts,
		createBackoff:  defaultCreateBackoff,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}
