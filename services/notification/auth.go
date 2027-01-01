package notification

import (
	"context"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/tokenverify"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// Reasons an ingest call is refused before it reaches the handler. They label
// the auth rejection metric, so they are a closed set: never put user input
// in one.
const (
	authReasonMissingToken = "missing_token"
	authReasonInvalidToken = "invalid_token"
	authReasonNotTrusted   = "not_trusted_service"
	authReasonUnsupported  = "unsupported_request"
)

// IdentityVerifier verifies a bearer token locally and reports who it names.
// *tokenverify.Verifier satisfies it.
type IdentityVerifier interface {
	VerifyIdentity(token string) (tokenverify.Identity, error)
}

// serviceNameContextKey is the unexported context key the interceptor stores
// the authenticated trusted service's name under, for IngestServer to read.
// PublishEventsRequest's NotificationEvent carries no source_service field
// (design doc 3.1節: "source_serviceはリクエストに含めない"), unlike
// AuditIngestService's RecordEventsRequest - so there is nothing in the
// request to check the auth'd peer against, and the peer's name must instead
// travel to the handler some other way.
type serviceNameContextKey struct{}

func withServiceName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, serviceNameContextKey{}, name)
}

// serviceNameFromContext returns the trusted service name
// NewIngestAuthInterceptor authenticated the call as. ok is false only if the
// interceptor did not run, which a correctly wired server never allows.
func serviceNameFromContext(ctx context.Context) (name string, ok bool) {
	name, ok = ctx.Value(serviceNameContextKey{}).(string)
	return name, ok
}

// NewIngestAuthInterceptor authenticates every NotificationIngestService call
// (notification-service-design.md 3.2節, ADR-0050 reused): the bearer token
// must verify locally (Unauthenticated otherwise) and name a trusted system
// service through the trusted_system_service claim (PermissionDenied
// otherwise). Unlike services/audit's equivalent there is no source_service
// field on the request to cross-check; instead the authenticated service name
// is attached to the context for IngestServer to stamp on every event it
// stores (mirrors services/audit.NewIngestAuthInterceptor).
//
// The verifier is expected to be built with the ingest-only audience
// (pkg/platformevents.IngestAudience), so a token minted for the gateway is
// refused here. It panics on a nil verifier: a worker wired without one must
// not start, rather than accept unauthenticated ingest.
func NewIngestAuthInterceptor(verifier IdentityVerifier, metrics Metrics, logger *slog.Logger) grpc.UnaryServerInterceptor {
	if verifier == nil {
		panic("notification: NewIngestAuthInterceptor requires a token verifier")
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
			// counter above is the standing signal.
			logger.DebugContext(ctx, "notification-worker: ingest token refused", "error", err)
			return nil, status.Error(codes.Unauthenticated, "invalid token")
		}
		// A tenant can name its own service account anything, so the name is
		// evidence only together with the trusted flag (ADR-0049).
		// Events are attributed to the service group when there is one, as in
		// caller.ServiceIdentity and Storage's bucket namespace (ADR-0092):
		// per-cluster accounts (ADR-0098) have no service name or one of their own
		// (build-<cluster>, DES-02), and the fan-out's permission key is per service.
		source := identity.ServiceGroup
		if source == "" {
			source = identity.ServiceName
		}
		if !identity.TrustedSystemService || source == "" {
			metrics.AuthRejected(ctx, authReasonNotTrusted)
			logger.WarnContext(ctx, "notification-worker: ingest caller is not a trusted system service",
				"principal_type", identity.Principal.Type, "principal_id", identity.Principal.ID)
			return nil, status.Error(codes.PermissionDenied, "caller is not a trusted system service")
		}
		// Only PublishEvents exists. A request of another type would reach the
		// handler with no service name check having been considered for it.
		if _, ok := req.(*notificationv1.PublishEventsRequest); !ok {
			metrics.AuthRejected(ctx, authReasonUnsupported)
			logger.WarnContext(ctx, "notification-worker: ingest request type is not supported",
				"authenticated_service", source)
			return nil, status.Error(codes.PermissionDenied, "request type is not supported")
		}
		return handler(withServiceName(ctx, source), req)
	}
}

// bearerToken returns the token of a single "Authorization: Bearer <token>"
// header. Anything else (absent, repeated, another scheme, empty token) is
// not a usable credential.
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
