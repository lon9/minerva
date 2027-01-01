// Package authz is the shared Go client wrapper for IamAuthzService (design
// doc 6.3): a thin gRPC client that calls the same-node IAM Authz Node Agent
// over a Unix Domain Socket, falling back to IAM Authz's cluster network
// address if that socket cannot be reached (design doc 6.6). Callers pass
// permission_key strings only; they never see IAM's internal bitmask/
// bit_index representation, and are not aware which of the two backends
// answered.
package authz

import (
	"context"
	"fmt"
	"net"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/grpckeepalive"
	"github.com/lon9/minerva/pkg/observability"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// Defaults every Dial caller shares: they name a node-local resource (the Node
// Agent's socket and the IAM Authz fallback address), not a per-service port.
const (
	DefaultNodeAgentSocketPath = "/tmp/minerva-iam-authz.sock"
	DefaultFallbackAddr        = "localhost:9095"
)

// udsProbeTimeout bounds how long Dial waits to find out whether the Node
// Agent's socket is currently accepting connections, before falling back.
const udsProbeTimeout = 200 * time.Millisecond

// Client wraps a gRPC connection to either the Node Agent (primary) or IAM
// Authz directly (fallback), exposing the same IamAuthzServiceClient
// interface either way.
type Client struct {
	iamv1.IamAuthzServiceClient
	conns []*grpc.ClientConn
}

// Dial connects to the Node Agent's Unix Domain Socket at udsPath. If that
// socket is not currently reachable, it falls back to dialing fallbackTarget
// (IAM Authz's cluster network address) directly (design doc 6.6). Either
// way the returned Client answers the same IamAuthzServiceClient calls;
// callers do not need to know which path was used.
//
// Both dial paths carry an OTel client StatsHandler (observability design
// doc 5章), so a caller's trace continues across the UDS/TCP boundary
// whichever backend answered - otelgrpc propagates via gRPC metadata, which
// works the same over either transport.
//
// Dial also records minerva.authz.client.backend (design doc 8章) with
// which backend it resolved to, so a sustained rise in the fallback count
// is directly observable as an ADR-0012 Node Agent health signal.
func Dial(udsPath, fallbackTarget string, opts ...grpc.DialOption) (*Client, error) {
	dialOpts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpckeepalive.DialOption(),
	}, opts...)

	fallbackConn, err := grpc.NewClient(fallbackTarget, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("authz: dial fallback target %q: %w", fallbackTarget, err)
	}

	if unixSocketReachable(udsPath) {
		if udsConn, err := grpc.NewClient("unix:"+udsPath, dialOpts...); err == nil {
			observability.RecordAuthzClientBackend(context.Background(), observability.BackendUDS)
			// The Node Agent can stop after Dial; decide per RPC so
			// authorization keeps working (IMP-29).
			conn := &failoverConn{primary: udsConn, fallback: fallbackConn}
			return &Client{
				IamAuthzServiceClient: iamv1.NewIamAuthzServiceClient(conn),
				conns:                 []*grpc.ClientConn{udsConn, fallbackConn},
			}, nil
		}
	}

	observability.RecordAuthzClientBackend(context.Background(), observability.BackendFallback)
	return &Client{
		IamAuthzServiceClient: iamv1.NewIamAuthzServiceClient(fallbackConn),
		conns:                 []*grpc.ClientConn{fallbackConn},
	}, nil
}

// failoverConn sends each unary RPC to the Node Agent first and retries it
// once against IAM Authz directly when the Node Agent is unavailable. Only
// codes.Unavailable triggers the retry: any other status is an answer (or a
// caller error) and must not be second-guessed, so authorization still fails
// closed.
type failoverConn struct {
	primary, fallback *grpc.ClientConn
}

func (f *failoverConn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	err := f.primary.Invoke(ctx, method, args, reply, opts...)
	if status.Code(err) != codes.Unavailable || ctx.Err() != nil {
		return err
	}
	observability.RecordAuthzClientBackend(ctx, observability.BackendFallback)
	return f.fallback.Invoke(ctx, method, args, reply, opts...)
}

// NewStream is not used by IamAuthzService (unary only); it goes to the
// fallback, which is always reachable by address.
func (f *failoverConn) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return f.fallback.NewStream(ctx, desc, method, opts...)
}

// Close releases the underlying gRPC connections.
func (c *Client) Close() error {
	var first error
	for _, conn := range c.conns {
		if err := conn.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// unixSocketReachable reports whether a listener is currently accepting
// connections at path. grpc.NewClient never dials eagerly, so without this
// synchronous pre-flight probe, a missing or stale Node Agent socket would
// go unnoticed until the first RPC times out - too late to fall back.
func unixSocketReachable(path string) bool {
	conn, err := net.DialTimeout("unix", path, udsProbeTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
