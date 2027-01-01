package audit

import (
	"context"
	"fmt"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/tokenverify"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// Reasons an ingest call is refused before it reaches the handler. They label
// the auth rejection metric, so they are a closed set: never put user input in
// one.
const (
	authReasonMissingToken   = "missing_token"
	authReasonInvalidToken   = "invalid_token"
	authReasonNotTrusted     = "not_trusted_service"
	authReasonSourceMismatch = "source_mismatch"
	authReasonUnsupported    = "unsupported_request"
)

// IdentityVerifier verifies a bearer token locally and reports who it names.
// *tokenverify.Verifier satisfies it.
type IdentityVerifier interface {
	VerifyIdentity(token string) (tokenverify.Identity, error)
}

// NewIngestAuthInterceptor authenticates every AuditIngestService call
// (audit-log-design.md 3.1節, ADR-0050): the bearer token must verify locally
// (Unauthenticated otherwise), name a trusted system service through the
// trusted_system_service claim (PermissionDenied otherwise), and every event in
// a RecordEvents request must carry that service's name as source_service. A
// request with any event under another name is refused whole, so nothing in it
// is recorded under a forged identity.
//
// The verifier is expected to be built with the ingest-only audience
// (ADR-0050 Decision 5), so a token minted for the gateway is refused here.
// It panics on a nil verifier: a writer wired without one must not start,
// rather than accept unauthenticated ingest.
func NewIngestAuthInterceptor(verifier IdentityVerifier, metrics Metrics, logger *slog.Logger) grpc.UnaryServerInterceptor {
	if verifier == nil {
		panic("audit: NewIngestAuthInterceptor requires a token verifier")
	}
	if metrics == nil {
		metrics = nopMetrics{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		token, ok := bearerToken(ctx)
		if !ok {
			metrics.AuthRejected(ctx, authReasonMissingToken)
			return nil, status.Error(codes.Unauthenticated, "missing or malformed bearer token")
		}
		identity, err := verifier.VerifyIdentity(token)
		if err != nil {
			metrics.AuthRejected(ctx, authReasonInvalidToken)
			// Debug, not Warn: anyone who can reach the port can present garbage
			// tokens, and a log line per call would let them flood the log. The
			// counter above is the standing signal; the reason is here for whoever
			// is diagnosing a misconfigured sender.
			logger.DebugContext(ctx, "audit-writer: ingest token refused", "error", err)
			return nil, status.Error(codes.Unauthenticated, "invalid token")
		}
		// A tenant can name its own service account anything, so the name is
		// evidence only together with the trusted flag (ADR-0049).
		// A per-cluster service account (ADR-0098) has a service group but no
		// service name; its events are attributed to the group.
		source := identity.ServiceName
		if source == "" {
			source = identity.ServiceGroup
		}
		if !identity.TrustedSystemService || source == "" {
			metrics.AuthRejected(ctx, authReasonNotTrusted)
			logger.WarnContext(ctx, "audit-writer: ingest caller is not a trusted system service",
				"principal_type", identity.Principal.Type, "principal_id", identity.Principal.ID)
			return nil, status.Error(codes.PermissionDenied, "caller is not a trusted system service")
		}
		// Only RecordEvents exists. A request of another type has not had its
		// source checked, so it is refused rather than passed on: whoever adds a
		// second RPC must extend this check on purpose.
		r, ok := req.(*auditv1.RecordEventsRequest)
		if !ok {
			metrics.AuthRejected(ctx, authReasonUnsupported)
			logger.WarnContext(ctx, "audit-writer: ingest request type has no source_service check",
				"authenticated_service", source, "request_type", fmt.Sprintf("%T", req))
			return nil, status.Error(codes.PermissionDenied, "request type is not supported")
		}
		if n := countForeignSources(r, source); n > 0 {
			metrics.AuthRejected(ctx, authReasonSourceMismatch)
			// The claimed names are the caller's input and are left out of the log.
			logger.WarnContext(ctx, "audit-writer: events name a source_service other than the authenticated service",
				"authenticated_service", source, "mismatched_events", n, "events", len(r.GetEvents()))
			return nil, status.Error(codes.PermissionDenied, "source_service does not match the authenticated service")
		}
		return handler(ctx, req)
	}
}

// bearerToken returns the token of a single "Authorization: Bearer <token>"
// header. Anything else (absent, repeated, another scheme, empty token) is not
// a usable credential.
func bearerToken(ctx context.Context) (string, bool) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", false
	}
	values := md.Get("authorization")
	if len(values) != 1 {
		return "", false
	}
	return tokenverify.BearerToken(values[0])
}

// countForeignSources counts the events whose source_service is not service.
// The comparison is exact: no case folding, trimming or prefix matching.
func countForeignSources(r *auditv1.RecordEventsRequest, service string) int {
	n := 0
	for _, e := range r.GetEvents() {
		if e.GetSourceService() != service {
			n++
		}
	}
	return n
}
