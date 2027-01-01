// Command mcp-adapter is the MCP Adapter's process entrypoint
// (mcp-adapter-design.md): it exposes the Control Plane's proto-annotated
// RPCs (ADR-0035) as MCP tools over Streamable HTTP, acting as its own
// OAuth 2.1 Resource Server (ADR-0034) rather than relying on Traefik's
// ForwardAuth chain.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/mcpaccess"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// tokenExtraKey is the auth.TokenInfo.Extra key tokenVerifierAdapter stores
// the raw, already-verified bearer token string under, so that
// forwardRequestToken can forward that exact token to the Control Plane
// (ADR-0034 Decision 2) without re-parsing the Authorization header itself.
const tokenExtraKey = "bearer_token"

// operatorScope is granted to a token whose signed is_operator claim is true
// (ADR-0049). The Operator listener requires it, so a tenant user's token is
// refused there with 403 instead of relying on the backend alone (TST-16 G-35).
const operatorScope = "operator"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// A second signal during a slow drain kills the process.
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := run(ctx)
	stop()
	if err != nil {
		log.Fatalf("mcp-adapter: %v", err)
	}
}

func run(ctx context.Context) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	// The adapter accepts only MCP clients' tokens: a gateway token, which may do
	// anything its user may, is refused (ADR-0034).
	verifier, err := tokenverify.NewJWKSVerifier(ctx, cfg.JWKSURL, cfg.JWTIssuer, mcpaccess.Audience)
	if err != nil {
		return fmt.Errorf("mcp-adapter: build token verifier: %w", err)
	}

	// The Operator listener (Tenant+Operator tools, ADR-0036) runs
	// alongside the Tenant listener in the same process, mirroring
	// cmd/iam-admin's IamPlatformAdminService second-listener pattern
	// (ADR-0022): it must never be reachable from the public Traefik
	// entryPoint the Tenant listener uses - see
	// deploy/helm/traefik/dynamic/mcp-adapter-operator-routers.yml.
	operatorMux, operatorConns, err := newMux(cfg, verifier, cfg.OperatorSelfURL, protomcp.AudienceOperator)
	if err != nil {
		return fmt.Errorf("mcp-adapter: Operator listener: %w", err)
	}
	defer func() { _ = operatorConns.Close() }()
	tenantMux, tenantConns, err := newMux(cfg, verifier, cfg.SelfURL, protomcp.AudienceTenant)
	if err != nil {
		return fmt.Errorf("mcp-adapter: Tenant listener: %w", err)
	}
	defer func() { _ = tenantConns.Close() }()
	endpoints, err := listenAll(
		listenerSpec{cfg.ListenAddr, httpserve.NewServer(tenantMux)},
		listenerSpec{cfg.OperatorListenAddr, httpserve.NewServer(operatorMux)},
		listenerSpec{cfg.MetricsAddr, newMetricsServer(cfg.MetricsAddr)},
	)
	if err != nil {
		return err
	}
	log.Printf("mcp-adapter: Tenant listener listening on %s", cfg.ListenAddr)
	log.Printf("mcp-adapter: Operator listener listening on %s (ADR-0036: must stay off the public Traefik entrypoint)", cfg.OperatorListenAddr)
	log.Printf("mcp-adapter: metrics listener listening on %s", cfg.MetricsAddr)
	return httpserve.All(ctx, shutdownTimeout, endpoints...)
}

// shutdownTimeout bounds how long SIGTERM waits for running tool calls. A
// client's open subscription stream also lasts until it is cut here.
const shutdownTimeout = 20 * time.Second

type listenerSpec struct {
	addr   string
	server *http.Server
}

// listenAll binds every address, or none of them.
func listenAll(specs ...listenerSpec) ([]httpserve.Endpoint, error) {
	endpoints := make([]httpserve.Endpoint, 0, len(specs))
	for _, spec := range specs {
		listener, err := net.Listen("tcp", spec.addr)
		if err != nil {
			for _, e := range endpoints {
				_ = e.Listener.Close()
			}
			return nil, fmt.Errorf("listen on %s: %w", spec.addr, err)
		}
		endpoints = append(endpoints, httpserve.Endpoint{Server: spec.server, Listener: listener})
	}
	return endpoints, nil
}

// tokenVerifierAdapter adapts *tokenverify.Verifier to
// go-sdk/auth.TokenVerifier (ADR-0034 Decision 2). The JWT verification
// logic itself (signature/iss/aud/exp/alg-allowlist) is unchanged - this
// only reshapes its result into the go-sdk's expected TokenInfo, and its
// error into one that unwraps to auth.ErrInvalidToken so
// auth.RequireBearerToken responds 401 (with WWW-Authenticate) rather than
// 500.
func tokenVerifierAdapter(v *tokenverify.Verifier) auth.TokenVerifier {
	return func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		identity, err := v.VerifyIdentity(token)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", auth.ErrInvalidToken, err)
		}
		info := &auth.TokenInfo{
			UserID: identity.Principal.ID,
			Extra:  map[string]any{tokenExtraKey: token},
		}
		// Only the MCP scopes are passed on: operatorScope comes from the signed
		// claim alone, never from a scope a client asked for.
		for _, scope := range identity.Scopes {
			if scope == mcpaccess.ScopeRead || scope == mcpaccess.ScopeWrite {
				info.Scopes = append(info.Scopes, scope)
			}
		}
		if identity.IsOperator {
			info.Scopes = append(info.Scopes, operatorScope)
		}
		return info, nil
	}
}

// requestTokenKey is the context key forwardRequestToken stores the current
// MCP request's bearer token under.
type requestTokenKey struct{}

// callerTokenSource is a paas.TokenSource that returns the already-verified
// bearer token of the MCP request being handled. It never falls back to another
// one: the connections using it are shared by every caller. The MCP Adapter
// never resolves or refreshes credentials itself - it is a Resource Server, not
// an OAuth client (ADR-0033 Decision 2 carried over) - it only forwards the
// token its caller presented.
type callerTokenSource struct{}

func (callerTokenSource) Token(ctx context.Context) (string, error) {
	if token, ok := ctx.Value(requestTokenKey{}).(string); ok {
		return token, nil
	}
	return "", errors.New("mcp-adapter: the request carries no verified token")
}

// forwardRequestToken puts each request's bearer token on the handler context.
// The *mcp.Server and its paas.Client outlive every token, so this is the only
// way a token reaches an RPC.
func forwardRequestToken(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if extra := req.GetExtra(); extra != nil && extra.TokenInfo != nil {
			if token, ok := extra.TokenInfo.Extra[tokenExtraKey].(string); ok {
				ctx = context.WithValue(ctx, requestTokenKey{}, token)
			}
		}
		return next(ctx, method, req)
	}
}

// requireScopes refuses with 403 a verified token that lacks any of scopes. It
// is not left to auth.RequireBearerToken, which would also name them in the 401
// challenge: a client then asks for exactly those, never for mcp:write, and
// "operator" is not an OAuth2 scope at all.
func requireScopes(next http.Handler, scopes []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := auth.TokenInfoFromContext(r.Context())
		for _, scope := range scopes {
			if info == nil || !slices.Contains(info.Scopes, scope) {
				http.Error(w, "insufficient scope", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// newMux builds the full HTTP handler tree: an unauthenticated RFC 9728
// Protected Resource Metadata endpoint (advertising selfURL as the
// resource), and every other path behind auth.RequireBearerToken guarding a
// Streamable HTTP MCP endpoint registering audience's tools (ADR-0034
// Decision 2, ADR-0036). Traefik in front of both the Tenant and Operator
// listeners this builds does TLS termination and reverse-proxying only - no
// ForwardAuth middleware (ADR-0034 Decision 4; see
// deploy/helm/traefik/dynamic/mcp-adapter-routers.yml and
// deploy/helm/traefik/dynamic/mcp-adapter-operator-routers.yml) - each listener verifies
// the Bearer token itself regardless of audience.
//
// The endpoint is stateless, so any replica can serve any request. A client of a
// protocol before 2026-07-28 therefore leaves no capabilities behind and is not
// offered destructive tools (ADR-0034). The returned io.Closer releases the
// Control Plane connections.
func newMux(cfg config, verifier *tokenverify.Verifier, selfURL string, audience protomcp.Audience) (*http.ServeMux, io.Closer, error) {
	servers, err := newToolServers(cfg, audience)
	if err != nil {
		return nil, nil, err
	}
	prmURL := strings.TrimSuffix(selfURL, "/") + "/.well-known/oauth-protected-resource"

	mcpHandler := mcp.NewStreamableHTTPHandler(func(req *http.Request) *mcp.Server {
		return servers.forScopes(auth.TokenInfoFromContext(req.Context()).Scopes)
	}, &mcp.StreamableHTTPOptions{
		Stateless: true,
		// Without it a call keeps running after its client is gone, e.g.
		// wait_for_resource polling against the caller's rate limit. Only
		// requests of protocol 2026-07-28 or later are cancelled.
		PropagateRequestCancellation: true,
	})

	requiredScopes := []string{mcpaccess.ScopeRead}
	if audience == protomcp.AudienceOperator {
		requiredScopes = append(requiredScopes, operatorScope)
	}
	bearerAuth := auth.RequireBearerToken(tokenVerifierAdapter(verifier), &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: prmURL,
		// tokenverify.Verifier already enforces `exp` itself
		// (jwt.WithExpirationRequired, pkg/tokenverify/verifier.go) before
		// tokenVerifierAdapter ever returns success, so this middleware's
		// own optional expiration re-check would just duplicate a check
		// that has already run - not a relaxation of anything real.
		AllowMissingExpiration: true,
	})

	mux := http.NewServeMux()
	mux.Handle("/.well-known/oauth-protected-resource", auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:             selfURL,
		AuthorizationServers: []string{cfg.JWTIssuer},
		// offline_access asks for the refresh token a long session needs.
		ScopesSupported: []string{mcpaccess.ScopeRead, mcpaccess.ScopeWrite, "offline_access"},
	}))
	mux.Handle("/", bearerAuth(requireScopes(mcpHandler, requiredScopes)))
	return mux, servers, nil
}
