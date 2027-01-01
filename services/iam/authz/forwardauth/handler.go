package forwardauth

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/mcpaccess"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/rbac"
)

// Response headers Traefik's ForwardAuth middleware forwards downstream on
// success (design doc 3). Traefik is responsible for stripping any
// client-supplied headers of the same name before layering these on, so
// downstream services can trust them without re-verifying the JWT
// themselves.
//
// The three status headers (ADR-0049) are only ever set when true, and an
// absent header means false. The client ID header is only ever set when the
// token has a client_id. Adding one here means adding it to Traefik's
// strip list and authResponseHeaders too (deploy/helm/traefik/dynamic/middlewares.yml,
// enforced by middlewares_test.go), or a client could forge it.
const (
	HeaderPrincipalType = "X-Minerva-Principal-Type"
	HeaderPrincipalID   = "X-Minerva-Principal-Id"

	// HeaderPrincipalOperator is "true" for a Platform Operator user.
	HeaderPrincipalOperator = "X-Minerva-Principal-Operator"
	// HeaderPrincipalTrustedSystemService is "true" for a registered trusted
	// system service account.
	HeaderPrincipalTrustedSystemService = "X-Minerva-Principal-Trusted-System-Service"
	// HeaderPrincipalServiceName is the trusted service's registered name.
	// It is only ever set together with HeaderPrincipalTrustedSystemService.
	HeaderPrincipalServiceName = "X-Minerva-Principal-Service-Name"

	// HeaderPrincipalServiceGroup is the service group the trusted service
	// belongs to (ADR-0098). Per-cluster service accounts share a group but
	// not a name, so system buckets are namespaced by it (ADR-0092).
	HeaderPrincipalServiceGroup = "X-Minerva-Principal-Service-Group"
	// HeaderPrincipalClientID is the OAuth2 client the token was issued to,
	// set for any principal type when the token carries one. It names the
	// application that acted, never the principal (the audit log records it
	// as metadata, audit-log-design.md 7章).
	HeaderPrincipalClientID = "X-Minerva-Principal-Client-Id"

	// HeaderForwardedURI is the request URI Traefik's ForwardAuth reports.
	HeaderForwardedURI = "X-Forwarded-Uri"

	headerTrue = "true"
)

// Handler is the HTTP endpoint Traefik's ForwardAuth middleware calls
// (design doc 2/3). A 200 response (with principal headers set) means the
// request may proceed; any other status means deny: 401 for a token that does
// not verify, 403 for an MCP token outside its scope, 429 for one over its rate
// limit (ADR-0162).
type Handler struct {
	Verifier *Verifier
	// MCPLimiter caps how often an MCP client calls (ADR-0162); nil is no cap.
	MCPLimiter MCPLimiter
	// Revocations refuses the MCP clients their Users removed (ADR-0169); nil
	// refuses none.
	Revocations Revocations
}

// Revocations reports whether principal removed the MCP client clientID.
type Revocations interface {
	ClientRevoked(ctx context.Context, principal rbac.Principal, clientID string) (bool, error)
}

// MCPLimiter counts one call by clientID on behalf of principalID, and returns
// how long to wait when it is over the limit (0: admitted).
type MCPLimiter interface {
	Allow(ctx context.Context, principalID, clientID string) (retryAfter time.Duration, err error)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	identity, err := h.Verifier.VerifyIdentity(token)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// An MCP client's token reaches only what its scope allows (ADR-0034).
	// Traefik sets X-Forwarded-Uri to the request it is asking about, over
	// anything the client sent (trustForwardHeader: false).
	if identity.MCP && !mcpaccess.Allows(forwardedPath(r), identity.Scopes) {
		writeMCPRefusal(w, r)
		return
	}

	if identity.MCP && h.Revocations != nil {
		revoked, err := h.Revocations.ClientRevoked(r.Context(), identity.Principal, identity.ClientID)
		if err != nil {
			slog.ErrorContext(r.Context(), "forwardauth: check removed MCP clients failed, denying", "error", err)
			writeCheckUnavailable(w, r)
			return
		}
		if revoked {
			writeClientRemoved(w, r)
			return
		}
	}

	if identity.MCP {
		if retryAfter := h.countMCPCall(r.Context(), identity.Principal.ID, identity.ClientID); retryAfter > 0 {
			writeRateLimited(w, r, retryAfter)
			return
		}
	}

	headerValue, ok := principalTypeHeaderValue(identity.Principal.Type)
	if !ok {
		// Verify already restricts principal_type to user/service_account,
		// so this is unreachable in practice; fail closed rather than
		// forward an unrecognized principal_type downstream regardless.
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	w.Header().Set(HeaderPrincipalType, headerValue)
	w.Header().Set(HeaderPrincipalID, identity.Principal.ID)
	if identity.ClientID != "" {
		w.Header().Set(HeaderPrincipalClientID, identity.ClientID)
	}
	if identity.IsOperator {
		w.Header().Set(HeaderPrincipalOperator, headerTrue)
	}
	if identity.TrustedSystemService {
		w.Header().Set(HeaderPrincipalTrustedSystemService, headerTrue)
		if identity.ServiceName != "" {
			w.Header().Set(HeaderPrincipalServiceName, identity.ServiceName)
		}
		if identity.ServiceGroup != "" {
			w.Header().Set(HeaderPrincipalServiceGroup, identity.ServiceGroup)
		}
	}
	w.WriteHeader(http.StatusOK)
}

// countMCPCall returns how long the caller has to wait, or 0 to go on. A count
// that cannot be taken lets the call through: the limit protects the control
// plane's load, while what the token may do is decided above (ADR-0162).
func (h *Handler) countMCPCall(ctx context.Context, principalID, clientID string) time.Duration {
	if h.MCPLimiter == nil {
		return 0
	}
	retryAfter, err := h.MCPLimiter.Allow(ctx, principalID, clientID)
	switch {
	case err != nil:
		slog.WarnContext(ctx, "forwardauth: MCP rate limit not applied", "error", err)
		observability.RecordMCPRateLimit(ctx, observability.MCPRateLimitError)
		return 0
	case retryAfter > 0:
		observability.RecordMCPRateLimit(ctx, observability.MCPRateLimitLimited)
	default:
		observability.RecordMCPRateLimit(ctx, observability.MCPRateLimitAllowed)
	}
	return retryAfter
}

// bearerToken extracts the token from a "Bearer <token>" Authorization
// header value. It rejects any other scheme and an empty token.
// forwardedPath is the path of the request ForwardAuth is deciding about.
func forwardedPath(r *http.Request) string {
	path, _, _ := strings.Cut(r.Header.Get(HeaderForwardedURI), "?")
	return path
}

func bearerToken(authorization string) (string, bool) {
	const prefix = "Bearer "
	if !strings.HasPrefix(authorization, prefix) {
		return "", false
	}
	token := strings.TrimPrefix(authorization, prefix)
	if token == "" {
		return "", false
	}
	return token, true
}

func principalTypeHeaderValue(t rbac.PrincipalType) (string, bool) {
	switch t {
	case rbac.PrincipalUser:
		return "user", true
	case rbac.PrincipalServiceAccount:
		return "service_account", true
	default:
		return "", false
	}
}
