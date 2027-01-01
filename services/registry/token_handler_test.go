package registry

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/pkg/tokenverify"
)

const testService = "registry.example.test"

type fakeAuthenticator struct {
	identity tokenverify.Identity
	err      error
}

func (f fakeAuthenticator) Authenticate(_ context.Context, user, pass string) (tokenverify.Identity, error) {
	if f.err != nil {
		return tokenverify.Identity{}, f.err
	}
	if user != "u" || pass != "p" {
		return tokenverify.Identity{}, ErrInvalidCredentials
	}
	return f.identity, nil
}

type recordingAudit struct{ events []auditlog.Event }

func (r *recordingAudit) Record(_ context.Context, e auditlog.Event) { r.events = append(r.events, e) }

type handlerFixture struct {
	handler http.Handler
	audit   *recordingAudit
	pub     *ecdsa.PublicKey
}

func newHandlerFixture(t *testing.T, auth Authenticating, allow map[[2]string]bool) handlerFixture {
	t.Helper()
	return newHandlerFixtureWith(t, auth, allow, nil)
}

func newRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func newHandlerFixtureWith(t *testing.T, auth Authenticating, allow map[[2]string]bool, tweak func(*TokenHandlerConfig)) handlerFixture {
	t.Helper()
	issuer, pub := newTestIssuer(t, 5*time.Minute)
	audit := &recordingAudit{}
	logger := slog.New(slog.DiscardHandler)
	cfg := TokenHandlerConfig{
		Service: testService, Realm: "https://registry.example.test/token",
		Authenticator: auth, Authorizer: NewAuthorizer(&fakeChecker{allow: allow}, logger),
		Issuer: issuer, Audit: audit, Logger: logger,
	}
	if tweak != nil {
		tweak(&cfg)
	}
	return handlerFixture{handler: NewTokenHandler(cfg), audit: audit, pub: pub}
}

func tokenRequest(t *testing.T, method, service string, scopes []string, user, pass string) *http.Request {
	t.Helper()
	q := url.Values{}
	if service != "" {
		q.Set("service", service)
	}
	for _, s := range scopes {
		q.Add("scope", s)
	}
	req := httptest.NewRequest(method, "/token?"+q.Encode(), nil)
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	return req
}

var userIdentity = tokenverify.Identity{Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "user-1"}, ClientID: "cli"}

func TestTokenHandlerIssuesTokenWithGrantedAccess(t *testing.T) {
	// Arrange
	f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, map[[2]string]bool{
		{testProjectID, PermissionRepositoriesRead}: true,
	})
	req := tokenRequest(t, http.MethodGet, testService, []string{repoScope("app", "pull,push")}, "u", "p")

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		IssuedAt    string `json:"issued_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if body.Token == "" || body.Token != body.AccessToken || body.ExpiresIn != 300 || body.IssuedAt == "" {
		t.Fatalf("body = %+v", body)
	}
	claims := parseTestToken(t, body.Token, f.pub)
	entries, _ := claims["access"].([]any)
	entry, _ := entries[0].(map[string]any)
	if actions, _ := entry["actions"].([]any); len(actions) != 1 || actions[0] != "pull" {
		t.Fatalf("granted actions = %v, want only pull", entry["actions"])
	}
	if claims["sub"] != "user-1" {
		t.Fatalf("sub = %v", claims["sub"])
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
}

func TestTokenHandlerIssuesEmptyAccessTokenForLoginWithoutScope(t *testing.T) {
	// Arrange: `docker login` calls /token with credentials and no scope.
	f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, nil)

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, tokenRequest(t, http.MethodGet, testService, nil, "u", "p"))

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(f.audit.events) != 0 {
		t.Fatalf("audit events = %v, want none for a scope-less login", f.audit.events)
	}
}

func TestTokenHandlerRejectsUnauthenticatedWithChallenge(t *testing.T) {
	tests := []struct {
		name       string
		user, pass string
	}{
		{"anonymous", "", ""},
		{"wrong password", "u", "wrong"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, nil)

			// Act
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, tokenRequest(t, http.MethodGet, testService, []string{repoScope("app", "pull")}, tt.user, tt.pass))

			// Assert
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if got := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic ") {
				t.Fatalf("WWW-Authenticate = %q, want a Basic challenge", got)
			}
			if strings.Contains(rec.Body.String(), "token\"") {
				t.Fatalf("body leaked a token: %s", rec.Body)
			}
		})
	}
}

func TestTokenHandlerAnswers503WhenAuthenticationBackendFails(t *testing.T) {
	// Arrange
	f := newHandlerFixture(t, fakeAuthenticator{err: errors.New("hydra down")}, nil)

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, tokenRequest(t, http.MethodGet, testService, nil, "u", "p"))

	// Assert
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "hydra") {
		t.Fatalf("body leaked backend detail: %s", rec.Body)
	}
}

func TestTokenHandlerRejectsWrongServiceAndMethod(t *testing.T) {
	// Arrange
	f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, nil)

	// Act
	wrongService := httptest.NewRecorder()
	f.handler.ServeHTTP(wrongService, tokenRequest(t, http.MethodGet, "other.example", nil, "u", "p"))
	missingService := httptest.NewRecorder()
	f.handler.ServeHTTP(missingService, tokenRequest(t, http.MethodGet, "", nil, "u", "p"))
	post := httptest.NewRecorder()
	f.handler.ServeHTTP(post, tokenRequest(t, http.MethodPost, testService, nil, "u", "p"))

	// Assert
	if wrongService.Code != http.StatusBadRequest || missingService.Code != http.StatusBadRequest {
		t.Fatalf("wrong/missing service = %d/%d, want 400", wrongService.Code, missingService.Code)
	}
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d, want 405", post.Code)
	}
}

func TestTokenHandlerRecordsOneAuditEventPerScope(t *testing.T) {
	// Arrange
	f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, map[[2]string]bool{
		{testProjectID, PermissionRepositoriesRead}: true,
	})
	scopes := []string{repoScope("a", "pull"), repoScope("b", "push"), "repository:" + testProjectID + "/../x:pull"}

	// Act
	f.handler.ServeHTTP(httptest.NewRecorder(), tokenRequest(t, http.MethodGet, testService, scopes, "u", "p"))

	// Assert: the forged scope has no project to attribute, so it is not recorded.
	if len(f.audit.events) != 2 {
		t.Fatalf("events = %d, want 2: %+v", len(f.audit.events), f.audit.events)
	}
	granted, denied := f.audit.events[0], f.audit.events[1]
	if granted.Action != "registry.tokens.issue" || granted.ProjectID != testProjectID || granted.ResourceID != "a" ||
		granted.ActorID != "user-1" || granted.ActorType != auditlog.ActorUser || granted.Outcome != auditlog.OutcomeSuccess {
		t.Fatalf("granted event = %+v", granted)
	}
	if denied.ResourceID != "b" || denied.Outcome != auditlog.OutcomeDenied {
		t.Fatalf("denied event = %+v", denied)
	}
	var meta struct {
		Requested []string `json:"requested_actions"`
		Granted   []string `json:"granted_actions"`
	}
	if err := json.Unmarshal([]byte(granted.Metadata), &meta); err != nil || len(meta.Requested) != 1 || len(meta.Granted) != 1 {
		t.Fatalf("metadata = %q (%v)", granted.Metadata, err)
	}
}

func TestTokenHandlerRejectsMoreScopesThanTheLimit(t *testing.T) {
	// Arrange: every scope costs CheckPermission calls and an audit event, so a
	// single valid credential must not be able to fan out without bound.
	f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, nil)
	scopes := make([]string, MaxScopesPerRequest+1)
	for i := range scopes {
		scopes[i] = repoScope("app", "pull")
	}

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, tokenRequest(t, http.MethodGet, testService, scopes, "u", "p"))

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if len(f.audit.events) != 0 {
		t.Fatalf("audit events = %d, want none", len(f.audit.events))
	}
}

func TestTokenHandlerAuditsEachDuplicateScopeWithItsOwnOutcome(t *testing.T) {
	// Arrange: pull is allowed, push is not; the same repository is requested twice.
	f := newHandlerFixture(t, fakeAuthenticator{identity: userIdentity}, map[[2]string]bool{
		{testProjectID, PermissionRepositoriesRead}: true,
	})
	scopes := []string{repoScope("app", "pull"), repoScope("app", "push")}

	// Act
	f.handler.ServeHTTP(httptest.NewRecorder(), tokenRequest(t, http.MethodGet, testService, scopes, "u", "p"))

	// Assert
	if len(f.audit.events) != 2 {
		t.Fatalf("events = %d, want 2", len(f.audit.events))
	}
	if f.audit.events[0].Outcome != auditlog.OutcomeSuccess || f.audit.events[1].Outcome != auditlog.OutcomeDenied {
		t.Fatalf("outcomes = %v/%v, want success/denied", f.audit.events[0].Outcome, f.audit.events[1].Outcome)
	}
}

func TestNewTokenHandlerAndAuthorizerTolerateNilLogger(t *testing.T) {
	// Arrange
	issuer, _ := newTestIssuer(t, 5*time.Minute)
	h := NewTokenHandler(TokenHandlerConfig{
		Service: testService, Realm: "r", Authenticator: fakeAuthenticator{err: errors.New("down")},
		Authorizer: NewAuthorizer(&fakeChecker{err: errors.New("down")}, nil), Issuer: issuer,
	})

	// Act
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, tokenRequest(t, http.MethodGet, testService, nil, "u", "p"))

	// Assert: the 503 path logs, which would panic on a nil logger.
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	_, _ = NewAuthorizer(&fakeChecker{err: errors.New("down")}, nil).Authorize(context.Background(), testPrincipal, []string{repoScope("a", "pull")})
}

func TestTokenHandlerAnswers503WithoutTokenOrAuditWhenAuthzIsDown(t *testing.T) {
	// Arrange
	issuer, _ := newTestIssuer(t, 5*time.Minute)
	audit := &recordingAudit{}
	logger := slog.New(slog.DiscardHandler)
	h := NewTokenHandler(TokenHandlerConfig{
		Service: testService, Realm: "r", Authenticator: fakeAuthenticator{identity: userIdentity},
		Authorizer: NewAuthorizer(&fakeChecker{err: errors.New("authz down")}, logger),
		Issuer:     issuer, Audit: audit, Logger: logger,
	})

	// Act
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, tokenRequest(t, http.MethodGet, testService, []string{repoScope("app", "pull")}, "u", "p"))

	// Assert
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After = %q, want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if strings.Contains(rec.Body.String(), "token") || len(audit.events) != 0 {
		t.Fatalf("body = %s, audit = %v; want no token and no denied audit", rec.Body, audit.events)
	}
}

type countingAuthenticator struct{ calls int }

func (c *countingAuthenticator) Authenticate(context.Context, string, string) (tokenverify.Identity, error) {
	c.calls++
	return tokenverify.Identity{}, ErrInvalidCredentials
}

func TestTokenHandlerRejectsOversizedBasicCredentialsWithoutCallingTheAuthenticator(t *testing.T) {
	// Arrange
	auth := &countingAuthenticator{}
	f := newHandlerFixture(t, auth, nil)
	req := tokenRequest(t, http.MethodGet, testService, nil, "u", strings.Repeat("x", MaxBasicCredentialLength+1))

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusUnauthorized || auth.calls != 0 {
		t.Fatalf("status = %d, authenticator calls = %d, want 401 and 0", rec.Code, auth.calls)
	}
}

func TestTokenHandlerLogsRefusedCredentialsWithClientIDAndRemoteAddr(t *testing.T) {
	// Arrange
	var buf strings.Builder
	issuer, _ := newTestIssuer(t, 5*time.Minute)
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	h := NewTokenHandler(TokenHandlerConfig{
		Service: testService, Realm: "r",
		Authenticator: fakeAuthenticator{identity: userIdentity},
		Authorizer:    NewAuthorizer(&fakeChecker{}, logger),
		Issuer:        issuer, Logger: logger,
	})
	req := tokenRequest(t, http.MethodGet, testService, nil, "bad-client", "wrong")
	req.RemoteAddr = "203.0.113.9:4242"

	// Act
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	// Assert
	out := buf.String()
	if rec.Code != http.StatusUnauthorized || !strings.Contains(out, "bad-client") || !strings.Contains(out, "203.0.113.9") {
		t.Fatalf("status = %d, log = %q", rec.Code, out)
	}
	if strings.Contains(out, "wrong") {
		t.Fatalf("log leaks the password: %q", out)
	}
}

func grantedActions(t *testing.T, rec *httptest.ResponseRecorder, pub *ecdsa.PublicKey) []any {
	t.Helper()
	var body struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	claims := parseTestToken(t, body.Token, pub)
	entries, _ := claims["access"].([]any)
	entry, _ := entries[0].(map[string]any)
	actions, _ := entry["actions"].([]any)
	return actions
}

func TestTokenHandlerLogsMalformedScopesWithPrincipalAndRemoteAddr(t *testing.T) {
	// Arrange
	var buf strings.Builder
	issuer, _ := newTestIssuer(t, 5*time.Minute)
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	h := NewTokenHandler(TokenHandlerConfig{
		Service: testService, Realm: "r",
		Authenticator: fakeAuthenticator{identity: userIdentity},
		Authorizer:    NewAuthorizer(&fakeChecker{}, logger),
		Issuer:        issuer, Audit: &recordingAudit{}, Logger: logger,
	})
	scopes := []string{"repository:../etc/passwd:pull", "repository:" + strings.Repeat("x", 4096) + ":pull"}
	req := tokenRequest(t, http.MethodGet, testService, scopes, "u", "p")
	req.RemoteAddr = "203.0.113.9:4242"

	// Act
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	// Assert
	out := buf.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (a malformed scope only loses its grant)", rec.Code)
	}
	for _, want := range []string{"malformed scope", "user-1", "203.0.113.9", "../etc/passwd"} {
		if !strings.Contains(out, want) {
			t.Fatalf("log lacks %q: %q", want, out)
		}
	}
	if strings.Contains(out, strings.Repeat("x", maxLoggedClientIDLength+1)) {
		t.Fatalf("log keeps an unbounded scope: %d bytes", len(out))
	}
}

func TestTokenHandlerDoesNotLogWellFormedScopes(t *testing.T) {
	// Arrange
	var buf strings.Builder
	issuer, _ := newTestIssuer(t, 5*time.Minute)
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	h := NewTokenHandler(TokenHandlerConfig{
		Service: testService, Realm: "r",
		Authenticator: fakeAuthenticator{identity: userIdentity},
		Authorizer:    NewAuthorizer(&fakeChecker{}, logger),
		Issuer:        issuer, Audit: &recordingAudit{}, Logger: logger,
	})
	req := tokenRequest(t, http.MethodGet, testService, []string{"repository:0a1b2c3d-0000-4000-8000-000000000000/app:pull"}, "u", "p")

	// Act
	h.ServeHTTP(httptest.NewRecorder(), req)

	// Assert
	if strings.Contains(buf.String(), "malformed scope") {
		t.Fatalf("well-formed scope was logged as malformed: %q", buf.String())
	}
}
