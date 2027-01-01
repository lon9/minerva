package workloadauth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeVerifier map[string]rbac.Principal

func (f fakeVerifier) VerifyIdentity(token string) (tokenverify.Identity, error) {
	p, ok := f[token]
	if !ok {
		return tokenverify.Identity{}, errors.New("bad token")
	}
	identity := tokenverify.Identity{Principal: p}
	if scope, isMCP := strings.CutPrefix(token, "mcp-"); isMCP {
		identity.MCP, identity.Scopes = true, []string{"mcp:" + scope}
		identity.ClientID = "agent-client"
	}
	return identity, nil
}

type fakeChecker struct {
	calls   atomic.Int32
	allowed bool
	err     error
	last    *iamv1.CheckPermissionRequest
}

func (c *fakeChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	c.calls.Add(1)
	c.last = in
	if c.err != nil {
		return nil, c.err
	}
	return &iamv1.CheckPermissionResponse{Allowed: c.allowed}, nil
}

func newHandler(c *fakeChecker, now func() time.Time) http.Handler {
	v := fakeVerifier{
		"user-token": {Type: rbac.PrincipalUser, ID: "user-1"},
		"sa-token":   {Type: rbac.PrincipalServiceAccount, ID: "sa-1"},
		"mcp-write":  {Type: rbac.PrincipalUser, ID: "user-1"},
		"mcp-read":   {Type: rbac.PrincipalUser, ID: "user-1"},
	}
	return NewHandler(v, c, slog.New(slog.NewTextHandler(io.Discard, nil)), WithClock(now))
}

func do(h http.Handler, path, authorization, spoofed string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	if spoofed != "" {
		req.Header.Set(HeaderPrincipalID, spoofed)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandler_missingBearerIs401WithChallenge(t *testing.T) {
	// Arrange
	h := newHandler(&fakeChecker{allowed: true}, time.Now)

	// Act
	rec := do(h, "/function/projects/p1", "", "")

	// Assert
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("code=%d challenge=%q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
}

func TestHandler_invalidTokenIs401AndSkipsPermissionCheck(t *testing.T) {
	// Arrange
	c := &fakeChecker{allowed: true}

	// Act
	rec := do(newHandler(c, time.Now), "/function/projects/p1", "Bearer nope", "")

	// Assert
	if rec.Code != http.StatusUnauthorized || c.calls.Load() != 0 {
		t.Fatalf("code=%d checks=%d", rec.Code, c.calls.Load())
	}
}

func TestHandler_withoutFunctionInvokeIs403(t *testing.T) {
	// Arrange
	c := &fakeChecker{allowed: false}

	// Act
	rec := do(newHandler(c, time.Now), "/function/projects/p1", "Bearer user-token", "")

	// Assert
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code=%d, want 403", rec.Code)
	}
}

func TestHandler_withFunctionInvokeIs200AndSetsPrincipalOverwritingSpoof(t *testing.T) {
	// Arrange
	c := &fakeChecker{allowed: true}

	// Act
	rec := do(newHandler(c, time.Now), "/function/projects/p1", "Bearer sa-token", "attacker")

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d, want 200", rec.Code)
	}
	if got := rec.Header().Get(HeaderPrincipalID); got != "sa-1" {
		t.Errorf("%s = %q, want sa-1", HeaderPrincipalID, got)
	}
	if c.last.GetProjectId() != "p1" || c.last.GetPermissionKey() != "function.functions.invoke" ||
		c.last.GetPrincipal().GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT {
		t.Errorf("request = %v", c.last)
	}
}

func TestHandler_authzFailureFailsClosedWith503(t *testing.T) {
	// Arrange
	c := &fakeChecker{err: errors.New("authz down")}

	// Act
	rec := do(newHandler(c, time.Now), "/function/projects/p1", "Bearer user-token", "")

	// Assert
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code=%d, want 503", rec.Code)
	}
}

func TestHandler_unknownRouteWithoutProjectIs404(t *testing.T) {
	// Arrange
	h := newHandler(&fakeChecker{allowed: true}, time.Now)

	// Act
	rec := do(h, "/", "Bearer user-token", "")

	// Assert
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code=%d, want 404", rec.Code)
	}
}

func TestHandler_cachesAllowUntilTTLThenRechecksSoRevocationLands(t *testing.T) {
	// Arrange
	now := time.Unix(1000, 0)
	c := &fakeChecker{allowed: true}
	h := newHandler(c, func() time.Time { return now })
	do(h, "/function/projects/p1", "Bearer user-token", "")

	// Act: within the TTL, then past it with the permission revoked
	do(h, "/function/projects/p1", "Bearer user-token", "")
	cachedChecks := c.calls.Load()
	now = now.Add(AllowTTL + time.Second)
	c.allowed = false
	rec := do(h, "/function/projects/p1", "Bearer user-token", "")

	// Assert
	if cachedChecks != 1 {
		t.Errorf("checks within TTL = %d, want 1", cachedChecks)
	}
	if rec.Code != http.StatusForbidden || c.calls.Load() != 2 {
		t.Errorf("after TTL: code=%d checks=%d, want 403 and 2", rec.Code, c.calls.Load())
	}
}

func TestHandler_authzErrorsAreNeverCached(t *testing.T) {
	// Arrange
	c := &fakeChecker{err: errors.New("down")}
	h := newHandler(c, time.Now)
	do(h, "/function/projects/p1", "Bearer user-token", "")

	// Act
	c.err = nil
	c.allowed = true
	rec := do(h, "/function/projects/p1", "Bearer user-token", "")

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d, want 200 once authz recovers", rec.Code)
	}
}

func TestHandler_applicationPathChecksApplicationInvoke(t *testing.T) {
	// Arrange
	c := &fakeChecker{allowed: true}

	// Act
	rec := do(newHandler(c, time.Now), "/application/projects/p1", "Bearer user-token", "")

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d, want 200", rec.Code)
	}
	if c.last.GetProjectId() != "p1" || c.last.GetPermissionKey() != "application.applications.invoke" {
		t.Errorf("request = %v", c.last)
	}
}

func TestHandler_functionAndApplicationAllowDecisionsAreCachedSeparately(t *testing.T) {
	// Arrange
	c := &fakeChecker{allowed: true}
	h := newHandler(c, time.Now)
	do(h, "/function/projects/p1", "Bearer user-token", "")

	// Act: the same principal and Project, but the other permission
	do(h, "/application/projects/p1", "Bearer user-token", "")

	// Assert
	if c.calls.Load() != 2 {
		t.Errorf("checks = %d, want 2 (function.functions.invoke does not imply application.applications.invoke)", c.calls.Load())
	}
}

func TestHandler_unknownKindOrBareProjectPathIs404(t *testing.T) {
	for _, path := range []string{"/projects/p1", "/job/projects/p1", "/application/projects/", "/application/projects/p1/x"} {
		// Arrange
		h := newHandler(&fakeChecker{allowed: true}, time.Now)

		// Act
		rec := do(h, path, "Bearer user-token", "")

		// Assert
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: code=%d, want 404", path, rec.Code)
		}
	}
}

// hangingChecker answers only when the request's context ends, like a call whose packets are
// dropped on the way to the Platform.
type hangingChecker struct{}

func (hangingChecker) CheckPermission(ctx context.Context, _ *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestHandler_unansweredAuthzCheckFailsClosedWith503BeforeTraefikGivesUp(t *testing.T) {
	h := NewHandler(fakeVerifier{"good": {Type: rbac.PrincipalUser, ID: "user-1"}}, hangingChecker{}, slog.New(slog.DiscardHandler),
		withCheckTimeout(10*time.Millisecond))
	rec := do(h, FunctionPathPrefix+"p1", "Bearer good", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestDefaultCheckTimeoutIsWellUnderTraefiksForwardAuthTimeout(t *testing.T) {
	// Traefik gives a ForwardAuth request 30s and then answers 500 itself (ADR-0142 wants 503).
	if checkTimeout <= 0 || checkTimeout > 10*time.Second {
		t.Fatalf("checkTimeout = %v, want within (0, 10s]", checkTimeout)
	}
}

func TestHandler_anMCPTokenReachesOnlyFunctionsAndOnlyWithTheWriteScope(t *testing.T) {
	cases := []struct {
		name, path, token string
		want              int
	}{
		{"write scope calls a function", "/function/projects/p1", "mcp-write", http.StatusOK},
		{"read scope does not", "/function/projects/p1", "mcp-read", http.StatusUnauthorized},
		{"an application is not reachable", "/application/projects/p1", "mcp-write", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &fakeChecker{allowed: true}

			rec := do(newHandler(c, time.Now), tc.path, "Bearer "+tc.token, "")

			if rec.Code != tc.want {
				t.Fatalf("code = %d, want %d", rec.Code, tc.want)
			}
			if tc.want != http.StatusOK && c.calls.Load() != 0 {
				t.Errorf("a refused token reached the permission check")
			}
		})
	}
}

// `applications proxy` sends the token in its own header, which the public route drops before the
// request reaches the Application (ADR-0163).
func TestHandler_applicationAcceptsTheProxyTokenHeader(t *testing.T) {
	cases := []struct {
		name, path, proxy, authorization string
		want                             int
	}{
		{"alone", "/application/projects/p1", "Bearer user-token", "", http.StatusOK},
		{"wins over the app's own Authorization", "/application/projects/p1", "Bearer user-token", "Bearer app-secret", http.StatusOK},
		{"an invalid one does not fall back", "/application/projects/p1", "Bearer nope", "Bearer user-token", http.StatusUnauthorized},
		{"an MCP token stays function-only", "/application/projects/p1", "Bearer mcp-write", "", http.StatusUnauthorized},
		{"ignored for a Function", "/function/projects/p1", "Bearer user-token", "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set(HeaderProxyAuthorization, tc.proxy)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			rec := httptest.NewRecorder()

			newHandler(&fakeChecker{allowed: true}, time.Now).ServeHTTP(rec, req)

			if rec.Code != tc.want {
				t.Fatalf("code = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

// An MCP token's client goes into the check and into the cache key, so that a
// removed client is refused while its user is not (ADR-0169).
func TestHandler_checksAnMCPTokensClientApartFromItsUser(t *testing.T) {
	c := &fakeChecker{allowed: true}
	h := newHandler(c, time.Now)

	do(h, "/function/projects/p1", "Bearer user-token", "")
	if got := c.last.GetClientId(); got != "" {
		t.Fatalf("client_id for a person's token = %q, want none", got)
	}
	do(h, "/function/projects/p1", "Bearer mcp-write", "")

	if got := c.last.GetClientId(); got != "agent-client" || c.calls.Load() != 2 {
		t.Fatalf("client_id = %q, checks = %d; want agent-client and 2", got, c.calls.Load())
	}
}
