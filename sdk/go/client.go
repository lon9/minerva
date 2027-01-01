package paas

import (
	// ManifestService has no client here (sdk/go/manifest applies directly), but
	// its descriptors must be linked for the tables built from the registry.
	"context"
	"fmt"

	_ "github.com/lon9/minerva/proto/paas/manifest/v1"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/sdk/go/ai"
	"github.com/lon9/minerva/sdk/go/application"
	"github.com/lon9/minerva/sdk/go/audit"
	"github.com/lon9/minerva/sdk/go/build"
	configclient "github.com/lon9/minerva/sdk/go/config"
	"github.com/lon9/minerva/sdk/go/database"
	"github.com/lon9/minerva/sdk/go/function"
	"github.com/lon9/minerva/sdk/go/iam"
	"github.com/lon9/minerva/sdk/go/internal/dial"
	"github.com/lon9/minerva/sdk/go/kv"
	"github.com/lon9/minerva/sdk/go/metering"
	"github.com/lon9/minerva/sdk/go/notification"
	"github.com/lon9/minerva/sdk/go/organization"
	"github.com/lon9/minerva/sdk/go/project"
	"github.com/lon9/minerva/sdk/go/pubsub"
	"github.com/lon9/minerva/sdk/go/registry"
	"github.com/lon9/minerva/sdk/go/release"
	"github.com/lon9/minerva/sdk/go/routing"
	"github.com/lon9/minerva/sdk/go/secret"
	"github.com/lon9/minerva/sdk/go/storage"
	"github.com/lon9/minerva/sdk/go/workloadobs"
	"github.com/lon9/minerva/sdk/go/workspace"
)

// TokenSource resolves a valid bearer access token on demand. *auth.Resolver
// (sdk/go/auth, design doc 4 章) satisfies this; WithTokenSource is how a
// Client is wired to it.
type TokenSource = dial.TokenSource

// config holds the resolved settings NewClient dials with. staticToken
// remains a stopgap for tests/simple scripts; production CLI/SDK use should
// prefer WithTokenSource (backed by the design doc 4 章 credential
// resolver), which resolves and refreshes a token per call.
type config struct {
	endpoint    string
	staticToken string
	tokenSource TokenSource
	dialOpts    []grpc.DialOption
}

// Option configures a Client via the functional options pattern (design doc
// 8 章).
type Option func(*config)

// WithEndpoint sets the Gateway host the Client dials (design doc 3 章).
// Required unless dial options already supply a working target (as tests do
// via withDialOptions + a bufconn dialer).
func WithEndpoint(gatewayHost string) Option {
	return func(c *config) { c.endpoint = gatewayHost }
}

// WithStaticToken pins a fixed bearer token for every RPC, bypassing the
// credential resolver entirely. This is a stopgap for Phase 1 only, to
// validate connection/interceptor plumbing before real auth (Phase 2,
// WithProfile/WithServiceAccountKey) lands.
func WithStaticToken(token string) Option {
	return func(c *config) { c.staticToken = token }
}

// WithTokenSource wires a Client to resolve (and refresh) its bearer token
// per call via ts, e.g. an *auth.Resolver (design doc 4 章). Takes priority
// over WithStaticToken if both are given.
func WithTokenSource(ts TokenSource) Option {
	return func(c *config) { c.tokenSource = ts }
}

// withDialOptions appends raw grpc.DialOptions. Unexported: it exists so
// tests can inject a bufconn dialer without exposing grpc internals to SDK
// consumers.
func withDialOptions(opts ...grpc.DialOption) Option {
	return func(c *config) { c.dialOpts = append(c.dialOpts, opts...) }
}

// Client is the entry point for the minerva Go SDK (design doc 8 章). Future
// services add one field here (design doc 8.2 章) without touching this
// type's existing fields.
type Client struct {
	conn *grpc.ClientConn

	Application  *application.Client
	Audit        *audit.Client
	Build        *build.Client
	Config       *configclient.Client
	Database     *database.Client
	KV           *kv.Client
	Function     *function.Client
	IAM          *iam.Client
	AI           *ai.Client
	Metering     *metering.Client
	Notification *notification.Client
	Organization *organization.Client
	Project      *project.Client
	PubSub       *pubsub.Client
	Registry     *registry.Client
	Release      *release.Client
	Routing      *routing.Client
	Secret       *secret.Client
	Storage      *storage.Client
	WorkloadObs  *workloadobs.Client
	Workspace    *workspace.Client
}

// NewClient dials the Gateway and returns a Client ready for service wrapper
// packages under sdk/go/... to build generated stub clients on top of.
func NewClient(ctx context.Context, opts ...Option) (*Client, error) {
	cfg := &config{}
	for _, opt := range opts {
		opt(cfg)
	}
	if cfg.endpoint == "" && len(cfg.dialOpts) == 0 {
		return nil, fmt.Errorf("paas: endpoint is required (use WithEndpoint)")
	}

	conn, err := dial.Dial(dial.Config{
		Endpoint:    cfg.endpoint,
		StaticToken: cfg.staticToken,
		TokenSource: cfg.tokenSource,
		DialOpts:    cfg.dialOpts,
	})
	if err != nil {
		return nil, fmt.Errorf("paas: %w", err)
	}
	return &Client{conn: conn, AI: ai.NewClient(conn), Application: application.NewClient(conn), Audit: audit.NewClient(conn), Build: build.NewClient(conn), Config: configclient.NewClient(conn), Database: database.NewClient(conn), KV: kv.NewClient(conn), Function: function.NewClient(conn), IAM: iam.NewClient(conn), Metering: metering.NewClient(conn), Notification: notification.NewClient(conn), Organization: organization.NewClient(conn), Project: project.NewClient(conn), PubSub: pubsub.NewClient(conn), Registry: registry.NewClient(conn), Release: release.NewClient(conn), Routing: routing.NewClient(conn), Secret: secret.NewClient(conn), Storage: storage.NewClient(conn), WorkloadObs: workloadobs.NewClient(conn), Workspace: workspace.NewClient(conn)}, nil
}

// Close releases the underlying gRPC connection.
func (c *Client) Close() error {
	return c.conn.Close()
}

// Conn exposes the underlying gRPC connection for sdk/go/... service wrapper
// packages (e.g. the Phase 3 sdk/go/iam package) to build generated stub
// clients on top of. Not meant for direct use by CLI/SDK consumers.
func (c *Client) Conn() *grpc.ClientConn {
	return c.conn
}
