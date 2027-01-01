package e2e

import (
	"context"
	"fmt"
	"testing"

	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const (
	e2eGitHubUserID = int64(4242)
	e2eGitHubEmail  = "gh-user@example.com"
)

// TestGitHubLoginThroughRealHydra_IssuesTokenForGitHubNumericIdentity drives
// ADR-0120's GitHub adapter through a real Hydra container: the authorize
// redirect carries PKCE, the code exchange sends the verifier, and the
// resulting user is keyed by (provider "github", numeric GitHub user id) with
// the primary verified email. Only GitHub itself is mocked.
func TestGitHubLoginThroughRealHydra_IssuesTokenForGitHubNumericIdentity(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	userRepo := repo.NewUserRepository(pool)

	github := newMockGitHubServer(t, e2eGitHubUserID, e2eGitHubEmail)

	iamAdminPort := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", iamAdminPort)
	hydra := startHydra(t, ctx, hydraTokenHookURL(iamAdminPort), iamAdminBaseURL, "")
	registerHydraClient(t, hydra.AdminBaseURL)
	startIAMAdmin(t, iamAdminPort, hydra.AdminBaseURL, github, userRepo,
		repo.NewServiceAccountRepository(pool), repo.NewPlatformOperatorRepository(pool), repo.NewTrustedSystemServiceRepository(pool))

	accessToken := driveLoginFlow(t, hydra, iamAdminBaseURL)

	verifier, err := forwardauth.NewJWKSVerifier(ctx, hydra.PublicBaseURL+"/.well-known/jwks.json", hydra.Issuer, e2eAudience)
	if err != nil {
		t.Fatalf("build forwardauth verifier: %v", err)
	}
	principal, err := verifier.Verify(accessToken)
	if err != nil {
		t.Fatalf("verify real Hydra-issued access token: %v", err)
	}
	if principal.Type != rbac.PrincipalUser || principal.ID == "" {
		t.Fatalf("principal = %+v, want a user with an id", principal)
	}

	// The same GitHub identity resolves to the user the login provisioned,
	// proving it was recorded under provider "github" with the numeric id.
	userID, created, err := userRepo.ResolveExternalIdentity(ctx, "github", fmt.Sprint(e2eGitHubUserID), e2eGitHubEmail)
	if err != nil {
		t.Fatalf("resolve github identity: %v", err)
	}
	if created {
		t.Error("ResolveExternalIdentity created a new user, want the one provisioned by the login")
	}
	if userID != principal.ID {
		t.Errorf("github identity user = %q, want token principal %q", userID, principal.ID)
	}
}
