// Package operator is the entry point for the Operator-facing Go SDK
// (docs/design/operator-cli-sdk-design.md 8 章), the counterpart to sdk/go's
// tenant-facing paas.Client. Kept as a separate facade rather than a field
// on paas.Client so a tenant-facing caller can never accidentally acquire
// Operator capabilities, and so the two connections' endpoints (public
// Gateway vs. Traefik's internal, ForwardAuth-guarded entryPoint,
// ADR-0022) stay structurally distinct.
package operator

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/sdk/go/aiplatform"
	"github.com/lon9/minerva/sdk/go/applicationplatform"
	"github.com/lon9/minerva/sdk/go/auditplatform"
	"github.com/lon9/minerva/sdk/go/databaseplatform"
	"github.com/lon9/minerva/sdk/go/functionplatform"
	"github.com/lon9/minerva/sdk/go/internal/dial"
	"github.com/lon9/minerva/sdk/go/meteringplatform"
	"github.com/lon9/minerva/sdk/go/notificationplatform"
	"github.com/lon9/minerva/sdk/go/organizationplatform"
	"github.com/lon9/minerva/sdk/go/platformadmin"
	"github.com/lon9/minerva/sdk/go/projectplatform"
	"github.com/lon9/minerva/sdk/go/pubsubplatform"
	"github.com/lon9/minerva/sdk/go/routingplatform"
	"github.com/lon9/minerva/sdk/go/storageplatform"
)

// TokenSource resolves a valid bearer access token on demand. *auth.Resolver
// (sdk/go/auth) satisfies this; it is the exact same credential machinery
// the tenant CLI/SDK uses (docs/design/operator-cli-sdk-design.md 4 章 - Operators
// are just Users, ADR-0017 Decision 3).
type TokenSource = dial.TokenSource

type config struct {
	endpoint    string
	staticToken string
	tokenSource TokenSource
	dialOpts    []grpc.DialOption
}

// Option configures a Client via the functional options pattern.
type Option func(*config)

// WithEndpoint sets the Traefik internal-entryPoint host the Client dials
// (docs/design/operator-cli-sdk-design.md 5 章). This must be the ForwardAuth-
// guarded internal route, never the public Gateway - IamPlatformAdminService
// cannot identify its caller over any other path (ADR-0022 Decision 2/3).
func WithEndpoint(internalEntryPointHost string) Option {
	return func(c *config) { c.endpoint = internalEntryPointHost }
}

// WithStaticToken pins a fixed bearer token for every RPC, bypassing the
// credential resolver entirely. A stopgap for tests/simple scripts.
func WithStaticToken(token string) Option {
	return func(c *config) { c.staticToken = token }
}

// WithTokenSource wires a Client to resolve (and refresh) its bearer token
// per call via ts, e.g. an *auth.Resolver. Takes priority over
// WithStaticToken if both are given.
func WithTokenSource(ts TokenSource) Option {
	return func(c *config) { c.tokenSource = ts }
}

// withDialOptions appends raw grpc.DialOptions. Unexported: it exists so
// tests can inject a bufconn dialer without exposing grpc internals to SDK
// consumers.
func withDialOptions(opts ...grpc.DialOption) Option {
	return func(c *config) { c.dialOpts = append(c.dialOpts, opts...) }
}

// Client is the entry point for the Operator-facing Go SDK. Future
// Operator-facing services (e.g. quotas/billing policy, ADR-0017's
// Consequences) add one field here without touching this type's existing
// fields, mirroring paas.Client's own extensibility pattern.
type Client struct {
	conn *grpc.ClientConn

	PlatformAdmin        *platformadmin.Client
	ProjectPlatform      *projectplatform.Client
	ApplicationPlatform  *applicationplatform.Client
	RoutingPlatform      *routingplatform.Client
	NotificationPlatform *notificationplatform.Client
	PubSubPlatform       *pubsubplatform.Client
	MeteringPlatform     *meteringplatform.Client
	DatabasePlatform     *databaseplatform.Client
	FunctionPlatform     *functionplatform.Client
	OrganizationPlatform *organizationplatform.Client
	StoragePlatform      *storageplatform.Client
	AIPlatform           *aiplatform.Client
	AuditPlatform        *auditplatform.Client
}

// NewClient dials Traefik's internal entryPoint and returns a Client ready
// for service wrapper packages under sdk/go/... to build generated stub
// clients on top of.
func NewClient(ctx context.Context, opts ...Option) (*Client, error) {
	cfg := &config{}
	for _, opt := range opts {
		opt(cfg)
	}
	if cfg.endpoint == "" && len(cfg.dialOpts) == 0 {
		return nil, fmt.Errorf("operator: endpoint is required (use WithEndpoint)")
	}

	conn, err := dial.Dial(dial.Config{
		Endpoint:    cfg.endpoint,
		StaticToken: cfg.staticToken,
		TokenSource: cfg.tokenSource,
		DialOpts:    cfg.dialOpts,
	})
	if err != nil {
		return nil, fmt.Errorf("operator: %w", err)
	}
	return &Client{
		conn:                 conn,
		PlatformAdmin:        platformadmin.NewClient(conn),
		ProjectPlatform:      projectplatform.NewClient(conn),
		ApplicationPlatform:  applicationplatform.NewClient(conn),
		RoutingPlatform:      routingplatform.NewClient(conn),
		NotificationPlatform: notificationplatform.NewClient(conn),
		PubSubPlatform:       pubsubplatform.NewClient(conn),
		OrganizationPlatform: organizationplatform.NewClient(conn),
		StoragePlatform:      storageplatform.NewClient(conn),
		MeteringPlatform:     meteringplatform.NewClient(conn),
		DatabasePlatform:     databaseplatform.NewClient(conn),
		FunctionPlatform:     functionplatform.NewClient(conn),
		AIPlatform:           aiplatform.NewClient(conn),
		AuditPlatform:        auditplatform.NewClient(conn),
	}, nil
}

// Close releases the underlying gRPC connection.
func (c *Client) Close() error {
	return c.conn.Close()
}

// Conn exposes the underlying gRPC connection for sdk/go/... service
// wrapper packages to build generated stub clients on top of. Not meant for
// direct use by CLI/SDK consumers.
func (c *Client) Conn() *grpc.ClientConn {
	return c.conn
}
