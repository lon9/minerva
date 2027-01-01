// Package svcauth is the shared client-side helper for authenticating one
// control-plane service to another. Inside the Platform cluster that is the
// plaintext (h2c) gRPC mesh (Traefik terminates TLS only at the edge,
// ADR-0002); from a workload cluster it is TLS (pkg/platformtls). Each
// service calls another as its own trusted ServiceAccount via Hydra's
// Client Credentials Grant (ADR-0025).
//
// cmd/iam-admin, cmd/project-admin, and cmd/notification-worker each used to
// hand-roll an identical PerRPCCredentials type plus a
// *ServiceAccountClientCredentialsConfig builder to do this; this package is
// the one place that logic lives now. pkg/platformevents.NewIngestCredentials
// builds its own credentials.PerRPCCredentials on top of Credentials here,
// rather than duplicating bearerCredentials a fourth time.
package svcauth

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lon9/minerva/pkg/grpckeepalive"
)

// GatewayAudience is the single JWT audience every first-party token carries
// and that Traefik ForwardAuth validates (ADR-0012). Every service's
// DialClient call and IAM Admin's Hydra client registration use this value.
const GatewayAudience = "minerva-gateway"

// Defaults applied to every connection Dial builds (IMP-29): a call whose
// caller set no deadline cannot hang forever on an unresponsive peer, and a
// silently dead connection is noticed.
const (
	DefaultCallTimeout = 30 * time.Second
)

// DefaultDeadline returns a unary interceptor that bounds a call by d unless
// the caller's context already carries a deadline. Streaming calls are not
// bounded (log tails and watches are meant to be long-lived).
func DefaultDeadline(d time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// Dial builds a gRPC client connection to endpoint, authenticated as the
// caller's own trusted ServiceAccount via Hydra's Client Credentials Grant:
// clientID/clientSecret against tokenURL, requesting audience. Every call
// automatically carries a fresh bearer token (the underlying oauth2 token
// source refreshes it as needed).
//
// The connection is plaintext unless opts say otherwise; they are applied last.
// A caller outside the Platform cluster passes pkg/platformtls's DialOptions
// there, and its Context as ctx so the token request trusts the same CA.
func Dial(ctx context.Context, endpoint, tokenURL, clientID, clientSecret, audience string, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	conn, err := grpc.NewClient(endpoint, append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithPerRPCCredentials(Credentials(ctx, tokenURL, clientID, clientSecret, audience)),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithChainUnaryInterceptor(DefaultDeadline(DefaultCallTimeout)),
		grpckeepalive.DialOption(),
	}, opts...)...)
	if err != nil {
		return nil, fmt.Errorf("svcauth: dial %s: %w", endpoint, err)
	}
	return conn, nil
}

// DialClient dials endpoint via Dial and wraps the resulting connection with
// newClient (a generated NewXServiceClient constructor), so a caller that
// just wants a typed client over a Hydra-authenticated connection - most of
// them - doesn't repeat Dial's own error handling.
func DialClient[T any](ctx context.Context, endpoint, tokenURL, clientID, clientSecret, audience string, newClient func(grpc.ClientConnInterface) T, opts ...grpc.DialOption) (T, error) {
	conn, err := Dial(ctx, endpoint, tokenURL, clientID, clientSecret, audience, opts...)
	if err != nil {
		var zero T
		return zero, err
	}
	return newClient(conn), nil
}

// Credentials builds the bearer-token PerRPCCredentials Dial attaches, for a
// caller that needs to pass them into its own grpc.NewClient call directly
// (alongside DialOptions Dial does not take).
//
// A fresh url.Values per call, never a shared package-level map: the token
// source (*clientcredentials.Config).TokenSource returns holds onto
// EndpointParams for its entire lifetime, so two callers sharing one map
// could mutate each other's audience out from under them.
func Credentials(ctx context.Context, tokenURL, clientID, clientSecret, audience string) credentials.PerRPCCredentials {
	cfg := clientcredentials.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     tokenURL,
		// Hydra registers these clients with client_secret_basic. Auto-detect
		// would retry a failed request as client_secret_post and surface
		// Hydra's invalid_client for that retry, hiding the original error.
		AuthStyle: oauth2.AuthStyleInHeader,
		// Hydra only issues an aud claim for audiences explicitly requested
		// here (and pre-authorized on the client) - without it the token's
		// aud is empty and the receiving service's ForwardAuth Verifier
		// (which requires aud contain its expected audience, ADR-0012)
		// rejects every call.
		EndpointParams: url.Values{"audience": {audience}},
	}
	return bearerCredentials{tokenSource: cfg.TokenSource(ctx)}
}

// bearerCredentials attaches a Hydra-issued bearer token to every call while
// tolerating plaintext transport. google.golang.org/grpc/credentials/oauth.TokenSource
// can't be reused for this: its RequireTransportSecurity always reports true
// (fixable by embedding-and-overriding), but its GetRequestMetadata *also*
// unconditionally calls credentials.CheckSecurityLevel(..., PrivacyAndIntegrity)
// - a check with no override hook - so every RPC still fails with "requires
// SecurityLevel PrivacyAndIntegrity; connection has NoSecurity" regardless.
// Implementing credentials.PerRPCCredentials directly from the underlying
// oauth2.TokenSource sidesteps that check entirely.
type bearerCredentials struct {
	tokenSource oauth2.TokenSource
}

func (c bearerCredentials) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	token, err := c.tokenSource.Token()
	if err != nil {
		return nil, fmt.Errorf("svcauth: obtain token: %w", err)
	}
	return map[string]string{"authorization": token.Type() + " " + token.AccessToken}, nil
}

func (bearerCredentials) RequireTransportSecurity() bool { return false }
