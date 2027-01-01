// Package database wraps the generated DatabaseService gRPC stub
// (docs/design/cli-sdk-design.md 8.2 章) with a 1:1, UX-free client: no
// confirmation prompts, no output formatting, just proto-faithful methods
// plus List* iteration hidden behind sdk/go/internal/paging. The minerva CLI
// (cli/pkg/database) is the only place that layer of judgment belongs. It
// never talks to DatabasePlatformAdminService (Operator or trusted system service, no tenant SDK).
package database

import (
	"time"

	"google.golang.org/grpc"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

// Client is the design doc 8 章 paas.Client.Database field's type.
type Client struct {
	svc databasev1.DatabaseServiceClient

	createAttempts int
	createBackoff  time.Duration
}

// Default CreateDatabase retry policy: the first workload created in an
// Environment returns UNAVAILABLE until the Orchestrator has created the
// Namespace, which normally takes a few seconds (same as Applications).
const (
	defaultCreateAttempts = 5
	defaultCreateBackoff  = time.Second
)

// Option customizes a Client.
type Option func(*Client)

// WithCreateRetry sets how many times CreateDatabase is attempted in total
// (attempts >= 1) and the fixed delay between attempts when the server answers
// UNAVAILABLE.
func WithCreateRetry(attempts int, backoff time.Duration) Option {
	return func(c *Client) {
		c.createAttempts = max(attempts, 1)
		c.createBackoff = backoff
	}
}

// NewClient builds a database.Client on top of an already-dialed connection
// (paas.Client.Conn(), which has auth/interceptor plumbing already wired -
// design doc 3-4 章). Callers never construct the generated stub client
// themselves.
func NewClient(cc grpc.ClientConnInterface, opts ...Option) *Client {
	c := &Client{
		svc:            databasev1.NewDatabaseServiceClient(cc),
		createAttempts: defaultCreateAttempts,
		createBackoff:  defaultCreateBackoff,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}
