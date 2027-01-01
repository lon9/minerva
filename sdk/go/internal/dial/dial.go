// Package dial holds the "dial + bearer interceptor" gRPC connection setup
// shared by every top-level SDK facade under sdk/go (paas.NewClient,
// operator.NewClient, docs/design/operator-cli-sdk-design.md 2 章). It exists so the
// two facades cannot drift on how a bearer token is attached or how a
// resolution failure is mapped to a gRPC status - both security-relevant
// behaviors that should have exactly one implementation.
package dial

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// TokenSource resolves a valid bearer access token on demand. *auth.Resolver
// (sdk/go/auth) satisfies this.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// Config holds the resolved settings Dial connects with.
type Config struct {
	// Endpoint is where Dial connects. "https://host[:port]" uses TLS, verified against the system
	// roots (port 443 by default). "host:port", "http://host:port" and gRPC resolver targets
	// ("dns:///...") are plaintext, for a loopback port-forward, an SSH tunnel or in-cluster use.
	// Required unless DialOpts already supplies a working target (as tests do via a bufconn dialer).
	Endpoint string
	// StaticToken pins a fixed bearer token for every RPC, bypassing
	// TokenSource entirely. A stopgap for simple scripts/tests; TokenSource
	// takes priority when both are set.
	StaticToken string
	TokenSource TokenSource
	// DialOpts are appended after the package's own required options
	// (transport credentials, the bearer interceptor), letting callers (or
	// tests) add e.g. a bufconn dialer.
	DialOpts []grpc.DialOption
	// CallTimeout bounds a unary call whose context carries no deadline, so
	// an unresponsive gateway cannot hang the caller forever (IMP-29).
	// Zero means DefaultCallTimeout. Streams are never bounded (log tails
	// and watches are long-lived).
	CallTimeout time.Duration
}

const httpsPort = "443"

// DefaultCallTimeout is the deadline given to a unary call that has none.
const DefaultCallTimeout = 30 * time.Second

// Dial establishes a gRPC connection with bearer-token unary and stream
// interceptors wired from cfg. Callers (paas.NewClient, operator.NewClient) are
// responsible for their own error-message prefixing.
func Dial(cfg Config) (*grpc.ClientConn, error) {
	if cfg.Endpoint == "" && len(cfg.DialOpts) == 0 {
		return nil, fmt.Errorf("endpoint is required")
	}

	callTimeout := cfg.CallTimeout
	if callTimeout <= 0 {
		callTimeout = DefaultCallTimeout
	}

	target, useTLS, err := parseEndpoint(cfg.Endpoint)
	if err != nil {
		return nil, err
	}
	creds := insecure.NewCredentials()
	if useTLS {
		creds = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	}

	dialOpts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithChainUnaryInterceptor(
			defaultDeadlineInterceptor(callTimeout),
			bearerTokenInterceptor(cfg.TokenSource, cfg.StaticToken),
		),
		grpc.WithChainStreamInterceptor(bearerTokenStreamInterceptor(cfg.TokenSource, cfg.StaticToken)),
	}, cfg.DialOpts...)

	conn, err := grpc.NewClient(target, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("dial %q: %w", cfg.Endpoint, err)
	}
	return conn, nil
}

// parseEndpoint turns Config.Endpoint into a gRPC target and says whether to use TLS.
func parseEndpoint(endpoint string) (target string, useTLS bool, err error) {
	if rest, ok := strings.CutPrefix(endpoint, "http://"); ok {
		return strings.TrimSuffix(rest, "/"), false, nil
	}
	if !strings.HasPrefix(endpoint, "https://") {
		return endpoint, false, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", false, fmt.Errorf("endpoint %q: %w", endpoint, err)
	}
	if u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", false, fmt.Errorf("endpoint %q must be https://host[:port]", endpoint)
	}
	port := u.Port()
	if port == "" {
		port = httpsPort
	}
	return net.JoinHostPort(u.Hostname(), port), true, nil
}

// bearerTokenInterceptor attaches "authorization: Bearer <token>" gRPC
// metadata to every unary call. When ts is set it is resolved fresh on every
// call (letting the resolver decide whether that means returning a cached
// token or refreshing); ts takes priority over the fixed staticToken
// fallback. A resolution failure is mapped to a gRPC status (see
// resolveFailureCode) rather than surfaced as a transport-level error, so
// callers (the CLI's error mapping) can treat a refused credential the same as
// the server itself rejecting an expired/invalid token.
func bearerTokenInterceptor(ts TokenSource, staticToken string) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		ctx, err := withBearerToken(ctx, ts, staticToken)
		if err != nil {
			return err
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// bearerTokenStreamInterceptor is bearerTokenInterceptor for streaming RPCs
// (server-streaming logs and watches): the token is resolved once, when the
// stream opens.
func bearerTokenStreamInterceptor(ts TokenSource, staticToken string) grpc.StreamClientInterceptor {
	return func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		ctx, err := withBearerToken(ctx, ts, staticToken)
		if err != nil {
			return nil, err
		}
		return streamer(ctx, desc, cc, method, opts...)
	}
}

func withBearerToken(ctx context.Context, ts TokenSource, staticToken string) (context.Context, error) {
	token := staticToken
	if ts != nil {
		resolved, err := ts.Token(ctx)
		if err != nil {
			return ctx, status.Errorf(resolveFailureCode(err), "resolve credentials: %v", err)
		}
		token = resolved
	}
	if token != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	}
	return ctx, nil
}

// resolveFailureCode says why no token could be resolved. Only a credential
// that is missing or was refused is Unauthenticated; a token endpoint that
// cannot answer is a failure to retry, not one a new login would fix.
func resolveFailureCode(err error) codes.Code {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return codes.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return codes.Canceled
	}
	if rejected, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		if r := rejected.Response; r != nil && (r.StatusCode >= http.StatusInternalServerError || r.StatusCode == http.StatusTooManyRequests) {
			return codes.Unavailable
		}
		return codes.Unauthenticated
	}
	if _, ok := errors.AsType[net.Error](err); ok {
		return codes.Unavailable
	}
	return codes.Unauthenticated
}

// defaultDeadlineInterceptor bounds a unary call by d unless the caller's
// context already carries a deadline. It runs before the bearer interceptor
// so a slow token resolution is bounded too.
func defaultDeadlineInterceptor(d time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}
