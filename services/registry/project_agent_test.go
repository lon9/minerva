package registry

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

const (
	testAgentPrincipal = "project-agent:" + testProjectID
	testPodToken       = "pod-sa-token"
)

type fakeProjectAgentResolver struct {
	agent    ProjectAgent
	err      error
	gotToken string
}

func (f *fakeProjectAgentResolver) ResolveProjectAgent(_ context.Context, token string) (ProjectAgent, error) {
	f.gotToken = token
	return f.agent, f.err
}

func defaultAgent() ProjectAgent {
	return ProjectAgent{Principal: testAgentPrincipal, ProjectID: testProjectID, ClusterID: "alpha", Namespace: "env-1", ServiceAccount: "web"}
}

type agentFixture struct {
	handlerFixture
	checker  *fakeChecker
	resolver *fakeProjectAgentResolver
}

func newAgentFixture(t *testing.T, resolver *fakeProjectAgentResolver, allow map[[2]string]bool) agentFixture {
	t.Helper()
	checker := &fakeChecker{allow: allow}
	f := newHandlerFixtureWith(t, fakeAuthenticator{err: ErrInvalidCredentials}, allow, func(cfg *TokenHandlerConfig) {
		cfg.Authorizer = NewAuthorizer(checker, slog.New(slog.DiscardHandler))
		cfg.ProjectAgents = resolver
	})
	return agentFixture{handlerFixture: f, checker: checker, resolver: resolver}
}

func agentPullRequest(t *testing.T, scopes ...string) *http.Request {
	t.Helper()
	return tokenRequest(t, http.MethodGet, testService, scopes, ProjectAgentUsername, testPodToken)
}

func TestTokenHandlerGrantsPullToAProjectAgentThatCheckPermissionAllows(t *testing.T) {
	// Arrange
	f := newAgentFixture(t, &fakeProjectAgentResolver{agent: defaultAgent()},
		map[[2]string]bool{{testProjectID, PermissionRepositoriesRead}: true})

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, agentPullRequest(t, repoScope("app", "pull,push")))

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if got := grantedActions(t, rec, f.pub); len(got) != 1 || got[0] != "pull" {
		t.Fatalf("granted = %v, want only pull", got)
	}
	if f.resolver.gotToken != testPodToken {
		t.Fatalf("resolver token = %q", f.resolver.gotToken)
	}
	if last := f.checker.last; last.GetPrincipal().GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT ||
		last.GetPrincipal().GetPrincipalId() != testProjectID {
		// role_bindings.principal_id is a uuid column; the type disambiguates, so
		// the id is the bare Project id, never the project-agent:<id> label.
		t.Fatalf("principal = %v", last.GetPrincipal())
	}
}

func TestTokenHandlerNeverAsksForPushPermissionOfAProjectAgent(t *testing.T) {
	// Arrange
	f := newAgentFixture(t, &fakeProjectAgentResolver{agent: defaultAgent()},
		map[[2]string]bool{{testProjectID, PermissionRepositoriesWrite}: true})

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, agentPullRequest(t, repoScope("app", "push")))

	// Assert
	if got := grantedActions(t, rec, f.pub); len(got) != 0 {
		t.Fatalf("granted = %v, want none", got)
	}
	if len(f.checker.calls) != 0 {
		t.Fatalf("CheckPermission called %v for a push-only scope", f.checker.calls)
	}
}

func TestTokenHandlerDeniesAProjectAgentWithoutPermission(t *testing.T) {
	// Arrange
	f := newAgentFixture(t, &fakeProjectAgentResolver{agent: defaultAgent()}, nil)

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, agentPullRequest(t, repoScope("app", "pull")))

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := grantedActions(t, rec, f.pub); len(got) != 0 {
		t.Fatalf("granted = %v, want none", got)
	}
	if len(f.audit.events) != 1 || f.audit.events[0].Outcome != "denied" {
		t.Fatalf("audit = %+v", f.audit.events)
	}
}

func TestTokenHandlerAuditsTheDerivedNamespaceAndServiceAccount(t *testing.T) {
	// Arrange
	f := newAgentFixture(t, &fakeProjectAgentResolver{agent: defaultAgent()},
		map[[2]string]bool{{testProjectID, PermissionRepositoriesRead}: true})

	// Act
	f.handler.ServeHTTP(httptest.NewRecorder(), agentPullRequest(t, repoScope("app", "pull")))

	// Assert
	if len(f.audit.events) != 1 {
		t.Fatalf("audit = %+v", f.audit.events)
	}
	e := f.audit.events[0]
	if e.ActorID != testAgentPrincipal {
		t.Fatalf("actor = %q", e.ActorID)
	}
	for _, want := range []string{`"cluster_id":"alpha"`, `"namespace":"env-1"`, `"service_account":"web"`} {
		if !strings.Contains(e.Metadata, want) {
			t.Fatalf("metadata %s lacks %s", e.Metadata, want)
		}
	}
}

func TestTokenHandlerRefusesAPodTokenIAMRejects(t *testing.T) {
	// Arrange
	f := newAgentFixture(t, &fakeProjectAgentResolver{err: ErrProjectAgentRejected},
		map[[2]string]bool{{testProjectID, PermissionRepositoriesRead}: true})

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, agentPullRequest(t, repoScope("app", "pull")))

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if len(f.checker.calls) != 0 {
		t.Fatal("CheckPermission was called for a rejected token")
	}
}

func TestTokenHandlerAnswers503WhenIAMCannotResolveTheProjectAgent(t *testing.T) {
	// Arrange
	f := newAgentFixture(t, &fakeProjectAgentResolver{err: errors.New("iam down")}, nil)

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, agentPullRequest(t, repoScope("app", "pull")))

	// Assert
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestTokenHandlerAnswers503WhenCheckPermissionFailsForAProjectAgent(t *testing.T) {
	// Arrange
	f := newAgentFixture(t, &fakeProjectAgentResolver{agent: defaultAgent()}, nil)
	f.checker.err = errors.New("authz down")

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, agentPullRequest(t, repoScope("app", "pull")))

	// Assert
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestTokenHandlerWithoutResolverTreatsTheProjectAgentUsernameAsAnOrdinaryClientID(t *testing.T) {
	// Arrange
	f := newAgentFixture(t, nil, nil)
	f.handler = NewTokenHandler(TokenHandlerConfig{
		Service: testService, Realm: "r", Authenticator: fakeAuthenticator{err: ErrInvalidCredentials},
		Authorizer: NewAuthorizer(f.checker, slog.New(slog.DiscardHandler)), Issuer: mustIssuer(t),
	})

	// Act
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, agentPullRequest(t, repoScope("app", "pull")))

	// Assert
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func mustIssuer(t *testing.T) *TokenIssuer {
	t.Helper()
	issuer, _ := newTestIssuer(t, 5*time.Minute)
	return issuer
}

type fakeResolveClient struct {
	resp *iamv1.ResolveProjectAgentResponse
	err  error
	got  string
}

func (f *fakeResolveClient) ResolveProjectAgent(_ context.Context, in *iamv1.ResolveProjectAgentRequest, _ ...grpc.CallOption) (*iamv1.ResolveProjectAgentResponse, error) {
	f.got = in.GetToken()
	return f.resp, f.err
}

func TestIAMProjectAgentResolverMapsTheResponse(t *testing.T) {
	// Arrange
	client := &fakeResolveClient{resp: &iamv1.ResolveProjectAgentResponse{
		Principal: testAgentPrincipal, ProjectId: testProjectID, ClusterId: "alpha", Namespace: "env-1", ServiceAccount: "web",
	}}

	// Act
	agent, err := NewIAMProjectAgentResolver(client).ResolveProjectAgent(context.Background(), testPodToken)

	// Assert
	if err != nil || agent != defaultAgent() || client.got != testPodToken {
		t.Fatalf("agent = %+v, err = %v, sent = %q", agent, err, client.got)
	}
}

func TestIAMProjectAgentResolverMapsStatusCodes(t *testing.T) {
	tests := []struct {
		code     codes.Code
		rejected bool
	}{
		{codes.Unauthenticated, true},
		{codes.InvalidArgument, true},
		{codes.PermissionDenied, false},
		{codes.Unavailable, false},
		{codes.Internal, false},
	}
	for _, tt := range tests {
		t.Run(tt.code.String(), func(t *testing.T) {
			// Arrange
			resolver := NewIAMProjectAgentResolver(&fakeResolveClient{err: status.Error(tt.code, "x")})

			// Act
			_, err := resolver.ResolveProjectAgent(context.Background(), testPodToken)

			// Assert
			if errors.Is(err, ErrProjectAgentRejected) != tt.rejected || err == nil {
				t.Fatalf("err = %v, rejected want %v", err, tt.rejected)
			}
		})
	}
}

func TestIAMProjectAgentResolverRefusesAnEmptyPrincipal(t *testing.T) {
	// Arrange
	resolver := NewIAMProjectAgentResolver(&fakeResolveClient{resp: &iamv1.ResolveProjectAgentResponse{ProjectId: testProjectID}})

	// Act
	_, err := resolver.ResolveProjectAgent(context.Background(), testPodToken)

	// Assert
	if err == nil || errors.Is(err, ErrProjectAgentRejected) {
		t.Fatalf("err = %v, want an infrastructure error", err)
	}
}
