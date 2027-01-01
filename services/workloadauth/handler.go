// Package workloadauth implements workload-auth, the ForwardAuth target that
// guards a Function's or Application's public endpoint in IAM mode (ADR-0111,
// ADR-0122): it verifies the Bearer token locally and checks the workload
// kind's invoke permission on the workload's Project.
package workloadauth

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lon9/minerva/pkg/mcpaccess"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/function"
)

const (
	// HeaderPrincipalID carries the verified caller to the Function. It is
	// listed in the ForwardAuth middleware's authResponseHeaders, so Traefik
	// overwrites any value the client sent.
	HeaderPrincipalID = "X-Minerva-Principal-Id"

	// HeaderProxyAuthorization is where `minerva applications proxy` puts the caller's token
	// (ADR-0163). The Application's public route drops it in every auth mode, so unlike
	// Authorization it can never reach the Application. Read for Applications only.
	HeaderProxyAuthorization = "X-Minerva-Authorization"

	// FunctionPathPrefix and ApplicationPathPrefix prefix the Project id in the
	// ForwardAuth address the Orchestrator writes into each workload's
	// middleware (clients cannot choose it). The prefix selects the permission.
	FunctionPathPrefix    = "/function/projects/"
	ApplicationPathPrefix = "/application/projects/"

	// AllowTTL bounds how long a revoked permission keeps working (ADR-0111).
	AllowTTL = 30 * time.Second
	// DenyTTL is shorter so a fresh grant takes effect quickly.
	DenyTTL = 5 * time.Second

	// checkTimeout bounds one permission check. Packets dropped on the way to the Platform would
	// otherwise outlast Traefik's 30s ForwardAuth timeout, and Traefik then answers 500 instead of
	// our 503 (ADR-0142).
	checkTimeout = 5 * time.Second

	// maxCacheEntries keeps a flood of distinct principals from growing the
	// cache without bound; past it the cache is dropped and rebuilt.
	maxCacheEntries = 10000
)

// TokenVerifier is the local Bearer verification of pkg/tokenverify. One built
// with AcceptingMCP also admits MCP clients' tokens, which mayInvoke limits.
type TokenVerifier interface {
	VerifyIdentity(token string) (tokenverify.Identity, error)
}

// mayInvoke limits an MCP client's token to calling Functions, and only with
// the scope that allows changes (ADR-0113): InvokeFunction forwards it here.
func mayInvoke(identity tokenverify.Identity, permission string) bool {
	return !identity.MCP || permission == function.PermissionInvoke && slices.Contains(identity.Scopes, mcpaccess.ScopeWrite)
}

// Option configures a Handler.
type Option func(*Handler)

// WithClock overrides the time source (tests).
func WithClock(now func() time.Time) Option { return func(h *Handler) { h.now = now } }

// withCheckTimeout overrides checkTimeout (tests).
func withCheckTimeout(d time.Duration) Option { return func(h *Handler) { h.checkTimeout = d } }

// Handler is the ForwardAuth endpoint.
type Handler struct {
	verifier TokenVerifier
	checker  permcheck.Checker
	logger   *slog.Logger
	now      func() time.Time

	checkTimeout time.Duration

	mu    sync.Mutex
	cache map[string]cacheEntry
}

type cacheEntry struct {
	allowed bool
	expires time.Time
}

// NewHandler builds the Handler.
func NewHandler(verifier TokenVerifier, checker permcheck.Checker, logger *slog.Logger, opts ...Option) *Handler {
	h := &Handler{verifier: verifier, checker: checker, logger: logger, now: time.Now, checkTimeout: checkTimeout, cache: map[string]cacheEntry{}}
	for _, o := range opts {
		o(h)
	}
	return h
}

// invokePermissions maps a path prefix to the permission it checks.
var invokePermissions = map[string]string{
	FunctionPathPrefix:    function.PermissionInvoke,
	ApplicationPathPrefix: application.PermissionInvoke,
}

// routeOf splits a request path into the invoke permission and the Project id.
func routeOf(path string) (permission, projectID string, ok bool) {
	for prefix, permission := range invokePermissions {
		if id, found := strings.CutPrefix(path, prefix); found {
			if id == "" || strings.Contains(id, "/") {
				return "", "", false
			}
			return permission, id, true
		}
	}
	return "", "", false
}

// ServeHTTP answers 200 to let the request through, 401 for a missing or
// invalid token, 403 for a missing invoke permission, and 503 when the
// permission check itself fails (fail-closed).
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	permission, projectID, ok := routeOf(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	start := time.Now()
	outcome, cache := h.serve(w, r, permission, projectID)
	recordRequest(r.Context(), outcome, cache, time.Since(start))
}

// serve writes the response and reports the outcome and cache label for metrics.
func (h *Handler) serve(w http.ResponseWriter, r *http.Request, permission, projectID string) (outcome, cache string) {
	authorization := r.Header.Get("Authorization")
	if proxied := r.Header.Get(HeaderProxyAuthorization); proxied != "" && permission == application.PermissionInvoke {
		authorization = proxied
	}
	token, ok := tokenverify.BearerToken(authorization)
	if !ok {
		unauthorized(w)
		return outcomeUnauthenticated, cacheNone
	}
	identity, err := h.verifier.VerifyIdentity(token)
	if err != nil || !mayInvoke(identity, permission) {
		unauthorized(w)
		return outcomeUnauthenticated, cacheNone
	}
	principal := identity.Principal
	// Only an MCP client can be removed by its user (ADR-0169).
	clientID := ""
	if identity.MCP {
		clientID = identity.ClientID
	}
	allowed, hit, err := h.allowed(r, permission, projectID, principal, clientID)
	cache = cacheMiss
	if hit {
		cache = cacheHit
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "workload-auth: check permission failed, denying", "error", err)
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
		return outcomeUnavailable, cache
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return outcomeDenied, cache
	}
	w.Header().Set(HeaderPrincipalID, principal.ID)
	w.WriteHeader(http.StatusOK)
	return outcomeAllowed, cache
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

func (h *Handler) allowed(r *http.Request, permission, projectID string, p rbac.Principal, clientID string) (allowed, hit bool, err error) {
	key := permission + "|" + projectID + "|" + strconv.Itoa(int(p.Type)) + "|" + p.ID + "|" + clientID
	now := h.now()
	h.mu.Lock()
	e, found := h.cache[key]
	h.mu.Unlock()
	if found && now.Before(e.expires) {
		return e.allowed, true, nil
	}

	principalType := iamv1.PrincipalType_PRINCIPAL_TYPE_USER
	if p.Type == rbac.PrincipalServiceAccount {
		principalType = iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.checkTimeout)
	defer cancel()
	resp, err := h.checker.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId:     projectID,
		Principal:     &iamv1.Principal{PrincipalType: principalType, PrincipalId: p.ID},
		PermissionKey: permission,
		ClientId:      clientID,
	})
	if err != nil {
		return false, false, err
	}
	ttl := DenyTTL
	if resp.GetAllowed() {
		ttl = AllowTTL
	}
	h.mu.Lock()
	if len(h.cache) >= maxCacheEntries {
		h.cache = map[string]cacheEntry{}
	}
	h.cache[key] = cacheEntry{allowed: resp.GetAllowed(), expires: now.Add(ttl)}
	h.mu.Unlock()
	return resp.GetAllowed(), false, nil
}
