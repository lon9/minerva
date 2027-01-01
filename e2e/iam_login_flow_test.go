package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"testing"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	"github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const (
	e2eGoogleSubject    = "google-subject-e2e-1"
	e2eGoogleEmail      = "e2e-user@example.com"
	e2eHydraClientID    = "iam-web-console"
	e2eClientRedirect   = "https://iam.minerva.example/callback"
	e2eOAuthState       = "e2e-test-state-1234567890"
	e2eAudience         = "minerva-gateway"
	e2eProjectID        = "00000000-0000-0000-0000-0000000000e2"
	e2eGrantedPermKey   = "application.deploy"
	e2eUngrantedPermKey = "application.delete"
)

// TestGoogleLoginToCheckPermission_AllowsGrantedAndDeniesUngranted exercises
// docs/todo/iam-implementation-todo.md Phase 8's last item end to end: a user
// logs in via Google, receives a real Hydra-issued access token, and that
// token's resolved principal is allowed for a permission it was granted and
// denied for one it wasn't - all through the actual production
// hydralogin/forwardauth/authz code, a real Hydra container, and real
// Postgres/Valkey. Only Google itself is mocked.
func TestGoogleLoginToCheckPermission_AllowsGrantedAndDeniesUngranted(t *testing.T) {
	ctx := context.Background()

	pool := dbtest.NewPostgres(t)
	valkeyClient := dbtest.NewValkey(t)

	permRepo := repo.NewPermissionRepository(pool)
	roleRepo := repo.NewRoleRepository(pool)
	groupRepo := repo.NewGroupRepository(pool)
	bindingRepo := repo.NewRoleBindingRepository(pool)
	userRepo := repo.NewUserRepository(pool)
	serviceAccountRepo := repo.NewServiceAccountRepository(pool)

	roleID := seedGrantedPermission(t, ctx, permRepo, roleRepo)

	google := newMockGoogleServer(t, e2eGoogleSubject, e2eGoogleEmail)

	iamAdminPort := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", iamAdminPort)
	// Hydra calls the token hook from inside its own container, so unlike
	// urls.login/consent (fetched by this test's own host-side HTTP client,
	// for which 127.0.0.1 is correct) it must use host.docker.internal to
	// reach back out to the host (confirmed reachable in this environment).
	tokenHookURL := hydraTokenHookURL(iamAdminPort)

	hydra := startHydra(t, ctx, tokenHookURL, iamAdminBaseURL, "")
	registerHydraClient(t, hydra.AdminBaseURL)

	startIAMAdmin(t, iamAdminPort, hydra.AdminBaseURL, google, userRepo, serviceAccountRepo, repo.NewPlatformOperatorRepository(pool), repo.NewTrustedSystemServiceRepository(pool))

	accessToken := driveLoginFlow(t, hydra, iamAdminBaseURL)

	verifier, err := forwardauth.NewJWKSVerifier(ctx, hydra.PublicBaseURL+"/.well-known/jwks.json", hydra.Issuer, e2eAudience)
	if err != nil {
		t.Fatalf("build forwardauth verifier: %v", err)
	}
	principal, err := verifier.Verify(accessToken)
	if err != nil {
		t.Fatalf("verify real Hydra-issued access token: %v", err)
	}
	if principal.Type != rbac.PrincipalUser {
		t.Fatalf("principal.Type = %v, want PrincipalUser", principal.Type)
	}
	if principal.ID == "" {
		t.Fatal("principal.ID is empty")
	}

	if _, err := bindingRepo.Create(ctx, rbac.RoleBinding{
		ProjectID: e2eProjectID,
		Principal: principal,
		RoleID:    roleID,
	}); err != nil {
		t.Fatalf("create role binding: %v", err)
	}

	svc := authz.NewService(
		bindingRepo, groupRepo, roleRepo, permRepo,
		authz.WithEffectivePermissionsCache(cache.NewEffectivePermissionsCache(valkeyClient)),
	)

	allowed, err := svc.CheckPermission(ctx, e2eProjectID, principal, e2eGrantedPermKey)
	if err != nil {
		t.Fatalf("CheckPermission(%s): %v", e2eGrantedPermKey, err)
	}
	if !allowed {
		t.Errorf("CheckPermission(%s) = false, want true (granted via role binding)", e2eGrantedPermKey)
	}

	denied, err := svc.CheckPermission(ctx, e2eProjectID, principal, e2eUngrantedPermKey)
	if err != nil {
		t.Fatalf("CheckPermission(%s): %v", e2eUngrantedPermKey, err)
	}
	if denied {
		t.Errorf("CheckPermission(%s) = true, want false (never granted)", e2eUngrantedPermKey)
	}
}

// seedGrantedPermission registers the catalog entries for
// e2eGrantedPermKey/e2eUngrantedPermKey and a basic role granting only
// e2eGrantedPermKey, returning the role's id.
func seedGrantedPermission(t *testing.T, ctx context.Context, permRepo *repo.PermissionRepository, roleRepo *repo.RoleRepository) string {
	t.Helper()

	if _, err := permRepo.Create(ctx, "application", e2eGrantedPermKey, 0, rbac.TierAdmin); err != nil {
		t.Fatalf("register permission %s: %v", e2eGrantedPermKey, err)
	}
	if _, err := permRepo.Create(ctx, "application", e2eUngrantedPermKey, 1, rbac.TierAdmin); err != nil {
		t.Fatalf("register permission %s: %v", e2eUngrantedPermKey, err)
	}

	roleID, err := roleRepo.Create(ctx, repo.Role{
		Type:        "basic",
		Name:        "e2e-deployer",
		Permissions: rbac.NewPermissionSet().WithBit(0),
	})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	return roleID
}

// registerHydraClient provisions the first-party OAuth2 client the browser
// leg of the flow authenticates as, with e2eAudience pre-registered so the
// consent flow (see docs on hydralogin.HydraClient.AcceptConsentRequest) is
// actually allowed to grant it.
func registerHydraClient(t *testing.T, hydraAdminBaseURL string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"client_id":                  e2eHydraClientID,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"redirect_uris":              []string{e2eClientRedirect},
		"scope":                      "openid offline_access",
		"audience":                   []string{e2eAudience},
		"token_endpoint_auth_method": "none",
	})
	if err != nil {
		t.Fatalf("marshal hydra client registration: %v", err)
	}
	resp, err := http.Post(hydraAdminBaseURL+"/admin/clients", "application/json", jsonBody(body))
	if err != nil {
		t.Fatalf("register hydra client: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register hydra client: unexpected status %d", resp.StatusCode)
	}
}

// startIAMAdmin wires IAM Admin's real login/consent/token-hook HTTP
// handlers exactly as cmd/iam-admin/main.go does, bound to the fixed port
// Hydra's config was already written with (see freePort in hydra_test.go).
func startIAMAdmin(
	t *testing.T, port int, hydraAdminBaseURL string, google loginIdP,
	users *repo.UserRepository, serviceAccounts *repo.ServiceAccountRepository,
	platformOperators *repo.PlatformOperatorRepository, trustedSystemServices *repo.TrustedSystemServiceRepository,
) {
	t.Helper()
	startIAMAdminWithTokenHook(t, port, hydraAdminBaseURL, google, users, &hydralogin.TokenHookHandler{
		Accounts: serviceAccounts, Operators: platformOperators, TrustedServices: trustedSystemServices,
	})
}

// startIAMAdminWithTokenHook is startIAMAdmin with the token hook handler
// injected, so a test can observe or stub what Hydra's token hook receives.
func startIAMAdminWithTokenHook(t *testing.T, port int, hydraAdminBaseURL string, google loginIdP, users *repo.UserRepository, tokenHook http.Handler) {
	t.Helper()
	startIAMAdminWithLoginAudit(t, port, hydraAdminBaseURL, google, users, tokenHook, nil)
}

// startIAMAdminWithLoginAudit is startIAMAdminWithTokenHook with the callback
// handler's login audit injected (nil records nothing), so a test can observe
// what a real login records.
func startIAMAdminWithLoginAudit(t *testing.T, port int, hydraAdminBaseURL string, google loginIdP, users *repo.UserRepository, tokenHook http.Handler, audit *hydralogin.LoginAudit) {
	t.Helper()

	hydraClient := &hydralogin.HydraClient{AdminURL: hydraAdminBaseURL}

	providers, loginState := google.loginWiring(t, e2eHydraClientID, fmt.Sprintf("http://127.0.0.1:%d/iam/login/callback", port))

	mux := http.NewServeMux()
	mux.Handle("GET /iam/login", &hydralogin.LoginHandler{Hydra: hydraClient, Providers: providers, State: loginState})
	mux.Handle("GET /iam/login/callback", &hydralogin.CallbackHandler{Hydra: hydraClient, Providers: providers, State: loginState, Users: users, Audit: audit})
	mux.Handle("GET /iam/consent", &hydralogin.ConsentHandler{Hydra: hydraClient, FirstPartyClients: []string{e2eHydraClientID}})
	mux.Handle("GET /iam/logout", &hydralogin.LogoutHandler{Hydra: hydraClient})
	mux.Handle("POST /iam/token-hook", tokenHook)

	// Binding 127.0.0.1 only accepts loopback connections - Hydra's
	// token_hook POST arrives from the container's host.docker.internal
	// mapping, a different interface (the docker0 bridge gateway, an IPv4
	// address like 172.17.0.1, on Linux CI runners; an IPv6 host-gateway
	// address on Docker Desktop/WSL2), and gets refused there. An empty
	// host makes Go listen dual-stack on both families (bindv6only=0 is
	// the default), while still accepting 127.0.0.1 (used by
	// iamAdminBaseURL/waitForHTTP below).
	srv := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: mux}
	go srv.ListenAndServe()
	t.Cleanup(func() { srv.Close() })
	waitForHTTP(t, fmt.Sprintf("http://127.0.0.1:%d/iam/consent", port))
}

// driveLoginFlow plays the browser's role through the real OAuth2/OIDC
// Authorization Code flow against the real Hydra container and this test's
// own IAM Admin handlers, stopping short only of the actual redirect to
// Google (which real credentials would be needed for) - it jumps straight
// to CallbackHandler with a manufactured code, exactly like Google would
// have redirected back with one. Returns the real access token Hydra
// issues at the end.
func driveLoginFlow(t *testing.T, hydra hydraEndpoints, iamAdminBaseURL string) string {
	t.Helper()
	return driveLoginFlowTokens(t, hydra, iamAdminBaseURL, "openid").AccessToken
}

// e2eTokenSet is the token endpoint's response to the authorization code
// exchange. RefreshToken is only present when the flow requested (and the
// client was allowed) offline_access.
type e2eTokenSet struct {
	AccessToken  string
	RefreshToken string
}

// driveLoginFlowTokens is driveLoginFlow requesting scope, returning the
// refresh token alongside the access token.
func driveLoginFlowTokens(t *testing.T, hydra hydraEndpoints, iamAdminBaseURL, scope string) e2eTokenSet {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	authorizeURL := hydra.PublicBaseURL + "/oauth2/auth?" + url.Values{
		"client_id":     {e2eHydraClientID},
		"response_type": {"code"},
		"scope":         {scope},
		"audience":      {e2eAudience},
		"redirect_uri":  {e2eClientRedirect},
		"state":         {e2eOAuthState},
	}.Encode()

	loginURL := redirectLocation(t, client, authorizeURL, "initial authorize request")
	_ = requireQueryParam(t, loginURL, "login_challenge")

	// LoginHandler's own redirect (to Google) is not followed - Google
	// itself is mocked, so this test jumps straight to the callback with a
	// manufactured code, exactly as if Google had redirected back with one.
	idpAuthorizeURL := redirectLocation(t, client, loginURL, "GET /iam/login")
	callbackURL := redirectLocation(t, client, idpAuthorizeURL, "mock IdP authorize")
	loginVerifierURL := redirectLocation(t, client, callbackURL, "GET /iam/login/callback")

	consentURL := redirectLocation(t, client, loginVerifierURL, "resume authorize after login accepted")
	consentAcceptURL := redirectLocation(t, client, consentURL, "GET /iam/consent")
	finalRedirect := redirectLocation(t, client, consentAcceptURL, "resume authorize after consent accepted")

	authCode := requireQueryParam(t, finalRedirect, "code")

	tokenResp, err := client.PostForm(hydra.PublicBaseURL+"/oauth2/token", url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {authCode},
		"redirect_uri": {e2eClientRedirect},
		"client_id":    {e2eHydraClientID},
	})
	if err != nil {
		t.Fatalf("exchange code for token: %v", err)
	}
	defer tokenResp.Body.Close()

	var tokenBody struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		Error        string `json:"error"`
	}
	if err := json.NewDecoder(tokenResp.Body).Decode(&tokenBody); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokenResp.StatusCode != http.StatusOK || tokenBody.AccessToken == "" {
		if logs, err := hydra.Container.Logs(context.Background()); err == nil {
			b, _ := io.ReadAll(logs)
			t.Logf("hydra container logs:\n%s", b)
		}
		t.Fatalf("token exchange failed: status=%d error=%q", tokenResp.StatusCode, tokenBody.Error)
	}
	return e2eTokenSet{AccessToken: tokenBody.AccessToken, RefreshToken: tokenBody.RefreshToken}
}
