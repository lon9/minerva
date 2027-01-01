package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/caller"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const (
	platformStatusBootstrapEmail = "platform-status-operator@example.com"
	platformStatusTrustedName    = "project"
)

// platformStatusHarness is the production token path end to end for the
// platform status claims (ADR-0049): a real Hydra whose token hook is the
// real hydralogin.TokenHookHandler over real Postgres, whose access tokens
// pass through the real ForwardAuth handler into the real PlatformServer's
// guards. Only Google is mocked.
type platformStatusHarness struct {
	pool            *pgxpool.Pool
	hydra           hydraEndpoints
	iamAdminBaseURL string
	platform        iamv1connect.IamPlatformAdminServiceClient
	operators       *repo.PlatformOperatorRepository
	accounts        *admin.ServiceAccountService
	roleID          string
}

func startPlatformStatusHarness(t *testing.T) *platformStatusHarness {
	t.Helper()
	ctx := context.Background()

	pool := dbtest.NewPostgres(t)
	valkeyClient := dbtest.NewValkey(t)
	users := repo.NewUserRepository(pool)
	serviceAccounts := repo.NewServiceAccountRepository(pool)
	permissions := repo.NewPermissionRepository(pool)
	roles := repo.NewRoleRepository(pool)
	operators := repo.NewPlatformOperatorRepository(pool)
	trusted := repo.NewTrustedSystemServiceRepository(pool)
	roleID := seedGrantedPermission(t, ctx, permissions, roles)

	google := newMockGoogleServer(t, e2eGoogleSubject, platformStatusBootstrapEmail)
	port := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	hydra := startHydra(t, ctx, hydraTokenHookURL(port), iamAdminBaseURL, "")
	registerHydraClient(t, hydra.AdminBaseURL)
	hydraClient := &hydralogin.HydraClient{AdminURL: hydra.AdminBaseURL}

	providers, loginState := google.loginWiring(t, e2eHydraClientID, iamAdminBaseURL+"/iam/login/callback")

	accountsService := admin.NewServiceAccountService(serviceAccounts, hydraClient)
	roleBindingService := admin.NewRoleBindingService(repo.NewRoleBindingRepository(pool), cache.NewEffectivePermissionsCache(valkeyClient))
	platformServer := admin.NewPlatformServer(
		admin.NewCatalogService(permissions, roles), permissions, accountsService, nil,
		operatorE2EPlaceholderProjectID,
		admin.NewAccessRequestService(nil, roleBindingService),
		admin.NewPlatformOperatorService(operators, admin.NewUserService(users)),
		admin.NewTrustedSystemServiceService(trusted, accountsService, hydraClient),
		roleBindingService,
		admin.NewServiceGroupService(repo.NewGroupRepository(pool), admin.NewGroupMembershipService(repo.NewGroupRepository(pool), cache.NewEffectivePermissionsCache(valkeyClient)), operatorE2EPlaceholderProjectID),
	)
	platformPath, platformHandler := serveHandler(
		iamv1connect.RegisterIamPlatformAdminServiceHandler,
		platformServer,
		caller.ServiceBindingInterceptor(admin.PlatformServiceBindingPolicy()),
	)

	verifier, err := forwardauth.NewJWKSVerifier(ctx, hydra.PublicBaseURL+"/.well-known/jwks.json", hydra.Issuer, e2eAudience)
	if err != nil {
		t.Fatalf("build forwardauth verifier: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /iam/login", &hydralogin.LoginHandler{Hydra: hydraClient, Providers: providers, State: loginState})
	// Registering the bootstrap Operator inside the callback, before Hydra
	// issues the first token, is what makes their very first token carry
	// is_operator (ADR-0049 Risks: bootstrap ordering).
	mux.Handle("GET /iam/login/callback", &hydralogin.CallbackHandler{
		Hydra: hydraClient, Providers: providers, State: loginState, Users: users,
		Operators: operators, BootstrapOperatorEmail: platformStatusBootstrapEmail,
	})
	mux.Handle("GET /iam/consent", &hydralogin.ConsentHandler{Hydra: hydraClient, FirstPartyClients: []string{e2eHydraClientID}})
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{Accounts: serviceAccounts, Operators: operators, TrustedServices: trusted})
	mux.Handle(platformPath, forwardAuthMiddleware(verifier, platformHandler))

	// Dual-stack listener: Hydra's token hook arrives via the container's
	// host forwarding, not on the loopback interface (see startIAMAdmin).
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatalf("listen on iam-admin port %d: %v", port, err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(lis)
	t.Cleanup(func() { srv.Close() })
	waitForHTTP(t, iamAdminBaseURL+"/iam/consent")

	return &platformStatusHarness{
		pool:            pool,
		hydra:           hydra,
		iamAdminBaseURL: iamAdminBaseURL,
		platform:        iamv1connect.NewIamPlatformAdminServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, iamAdminBaseURL, connecthttp.WithReadMaxBytes(0)))),
		operators:       operators,
		accounts:        accountsService,
		roleID:          roleID,
	}
}

func bearer[T any](req *T, accessToken string) *T {
	connecttest.Header(req).Set("Authorization", "Bearer "+accessToken)
	return req
}

func requireConnectCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != want {
		t.Fatalf("err = %v, want a connect.Error with code %v", err, want)
	}
}

// accessTokenExt returns the token's "ext" claim without verifying its
// signature: only which claims the token hook put in it matters here.
func accessTokenExt(t *testing.T, token string) map[string]any {
	t.Helper()
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	ext, _ := claims["ext"].(map[string]any)
	return ext
}

// serviceAccountToken runs Hydra's client_credentials grant for a
// ServiceAccount created through ServiceAccountService.Create.
func (h *platformStatusHarness) serviceAccountToken(t *testing.T, clientID, clientSecret string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.hydra.PublicBaseURL+"/oauth2/token", strings.NewReader(url.Values{
		"grant_type": {"client_credentials"},
		"audience":   {e2eAudience},
	}.Encode()))
	if err != nil {
		t.Fatalf("build client_credentials request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(clientSecret))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("client_credentials grant: %v", err)
	}
	defer resp.Body.Close()

	var body struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode client_credentials response: %v", err)
	}
	if resp.StatusCode != http.StatusOK || body.AccessToken == "" {
		t.Fatalf("client_credentials grant failed: status=%d error=%q", resp.StatusCode, body.Error)
	}
	return body.AccessToken
}

func (h *platformStatusHarness) createServiceAccount(t *testing.T, name string) (id, clientID, clientSecret string) {
	t.Helper()
	account, clientID, clientSecret, err := h.accounts.Create(context.Background(), e2eProjectID, name)
	if err != nil {
		t.Fatalf("create service account %q: %v", name, err)
	}
	return account.ID, clientID, clientSecret
}

// TestPlatformOperatorClaim_GrantedAtLoginAndDroppedAtNextRefresh covers
// docs/todo/platform-status-claims-implementation-todo.md Phase 5: an Operator's
// first token already carries is_operator, so Operator-only RPCs pass; after
// the Operator is revoked, the next token (via refresh) no longer carries it
// and the same RPCs are refused.
func TestPlatformOperatorClaim_GrantedAtLoginAndDroppedAtNextRefresh(t *testing.T) {
	h := startPlatformStatusHarness(t)
	ctx := context.Background()

	// Arrange: the bootstrap Operator's first login
	tokens := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid offline_access")
	if tokens.RefreshToken == "" {
		t.Fatal("login returned no refresh_token")
	}

	// Assert: the very first token carries the claim and Operator-only RPCs pass
	if ext := accessTokenExt(t, tokens.AccessToken); ext["is_operator"] != true {
		t.Fatalf("first access token ext = %v, want is_operator=true (bootstrap Operator registered before the first token)", ext)
	}
	who, err := h.platform.WhoAmI(connecttest.ClientRequest(ctx, bearer(&iamv1.WhoAmIRequest{}, tokens.AccessToken)))
	if err != nil {
		t.Fatalf("WhoAmI: %v", err)
	}
	if !who.GetIsOperator() {
		t.Fatal("WhoAmI.IsOperator = false, want true")
	}
	if _, err := h.platform.ListOperators(connecttest.ClientRequest(ctx, bearer(&iamv1.ListOperatorsRequest{PageSize: 10}, tokens.AccessToken))); err != nil {
		t.Fatalf("ListOperators as Operator: %v, want allowed", err)
	}

	// Act: revoke the Operator, then refresh
	if err := h.operators.Revoke(ctx, who.GetUserId()); err != nil {
		t.Fatalf("revoke operator: %v", err)
	}
	refreshed := refreshAccessToken(t, h.hydra, tokens.RefreshToken)

	// Assert: the old token keeps working until it expires (ADR-0049
	// Decision 6: revocation lands at the next issuance, at most one access
	// token TTL later)...
	if _, err := h.platform.ListOperators(connecttest.ClientRequest(ctx, bearer(&iamv1.ListOperatorsRequest{PageSize: 10}, tokens.AccessToken))); err != nil {
		t.Errorf("ListOperators with the pre-revocation token: %v, want still allowed until it expires", err)
	}
	// ...but the refreshed one has lost the claim
	if ext := accessTokenExt(t, refreshed); ext["is_operator"] != nil {
		t.Errorf("refreshed access token ext = %v, want no is_operator claim", ext)
	}
	_, err = h.platform.ListOperators(connecttest.ClientRequest(ctx, bearer(&iamv1.ListOperatorsRequest{PageSize: 10}, refreshed)))
	requireConnectCode(t, err, connect.CodePermissionDenied)
	who, err = h.platform.WhoAmI(connecttest.ClientRequest(ctx, bearer(&iamv1.WhoAmIRequest{}, refreshed)))
	if err != nil {
		t.Fatalf("WhoAmI after revocation: %v", err)
	}
	if who.GetIsOperator() {
		t.Error("WhoAmI.IsOperator = true after revocation, want false")
	}
}

// TestTrustedSystemServiceClaim_GrantedRevokedAndNeverForATenantServiceAccount
// covers Phase 5's trusted service account flows: once an Operator registers
// a service account, its next token lets it call a trusted-service RPC;
// after the Operator removes it from the registry the next token is refused;
// and a tenant's service account is refused throughout.
func TestTrustedSystemServiceClaim_GrantedRevokedAndNeverForATenantServiceAccount(t *testing.T) {
	h := startPlatformStatusHarness(t)
	ctx := context.Background()

	operatorToken := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid").AccessToken
	trustedID, trustedClientID, trustedSecret := h.createServiceAccount(t, "project-service")
	// A tenant can name its own service account exactly like the trusted
	// service; only registry membership may confer the claims.
	_, tenantClientID, tenantSecret := h.createServiceAccount(t, platformStatusTrustedName)
	// ListRegisteredServices is open to an Operator or a trusted system service
	// and changes nothing, which makes it a clean probe of the claim itself.
	callTrustedRPC := func(accessToken string) error {
		_, err := h.platform.ListRegisteredServices(connecttest.ClientRequest(ctx, bearer(&iamv1.ListRegisteredServicesRequest{}, accessToken)))
		return err
	}

	// Before registration the service account is just another service account
	if _, err := h.platform.ListTrustedSystemServices(connecttest.ClientRequest(ctx, bearer(&iamv1.ListTrustedSystemServicesRequest{PageSize: 10}, operatorToken))); err != nil {
		t.Fatalf("ListTrustedSystemServices as Operator: %v", err)
	}
	requireConnectCode(t, callTrustedRPC(h.serviceAccountToken(t, trustedClientID, trustedSecret)), connect.CodePermissionDenied)

	// Act: an Operator registers it
	if _, err := h.platform.RegisterTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RegisterTrustedSystemServiceRequest{
		ServiceAccountId: trustedID, ServiceName: platformStatusTrustedName,
	}, operatorToken))); err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}

	// Assert: its next token carries the claims and the trusted RPC passes
	trustedToken := h.serviceAccountToken(t, trustedClientID, trustedSecret)
	ext := accessTokenExt(t, trustedToken)
	if ext["trusted_system_service"] != true || ext["service_name"] != platformStatusTrustedName {
		t.Errorf("trusted SA token ext = %v, want trusted_system_service=true service_name=%q", ext, platformStatusTrustedName)
	}
	if err := callTrustedRPC(trustedToken); err != nil {
		t.Fatalf("ListRegisteredServices as trusted service: %v, want allowed", err)
	}

	// Assert: the same-named tenant service account gets nothing
	tenantToken := h.serviceAccountToken(t, tenantClientID, tenantSecret)
	if ext := accessTokenExt(t, tenantToken); ext["trusted_system_service"] != nil || ext["service_name"] != nil {
		t.Errorf("tenant SA token ext = %v, want no trusted claims", ext)
	}
	requireConnectCode(t, callTrustedRPC(tenantToken), connect.CodePermissionDenied)

	// Act: the Operator removes it from the registry
	if _, err := h.platform.RevokeTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RevokeTrustedSystemServiceRequest{
		ServiceAccountId: trustedID,
	}, operatorToken))); err != nil {
		t.Fatalf("RevokeTrustedSystemService: %v", err)
	}

	// Assert: its next token has lost the claims and is refused
	revokedToken := h.serviceAccountToken(t, trustedClientID, trustedSecret)
	if ext := accessTokenExt(t, revokedToken); ext["trusted_system_service"] != nil {
		t.Errorf("post-revocation token ext = %v, want no trusted claims", ext)
	}
	requireConnectCode(t, callTrustedRPC(revokedToken), connect.CodePermissionDenied)
}

// TestTrustedSystemServiceBinding_AServiceReachesOnlyItsOwnPlatformRPCs
// covers ADR-0125's binding of trusted services to RPCs: a registered
// service passes the RPCs the policy lists for it and is refused every other
// one, including an Operator-only RPC its handler would otherwise admit it to.
func TestTrustedSystemServiceBinding_AServiceReachesOnlyItsOwnPlatformRPCs(t *testing.T) {
	h := startPlatformStatusHarness(t)
	ctx := context.Background()

	operatorToken := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid").AccessToken
	storageID, storageClientID, storageSecret := h.createServiceAccount(t, "storage-service")
	if _, err := h.platform.RegisterTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RegisterTrustedSystemServiceRequest{
		ServiceAccountId: storageID, ServiceName: "storage",
	}, operatorToken))); err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	storageToken := h.serviceAccountToken(t, storageClientID, storageSecret)

	// ListRegisteredServices is bound to project, ListTrustedSystemServices to
	// notification: storage reaches neither, though both handlers admit any
	// trusted service.
	_, err := h.platform.ListRegisteredServices(connecttest.ClientRequest(ctx, bearer(&iamv1.ListRegisteredServicesRequest{}, storageToken)))
	requireConnectCode(t, err, connect.CodePermissionDenied)
	_, err = h.platform.ListTrustedSystemServices(connecttest.ClientRequest(ctx, bearer(&iamv1.ListTrustedSystemServicesRequest{PageSize: 10}, storageToken)))
	requireConnectCode(t, err, connect.CodePermissionDenied)

	// The Operator is not narrowed by the binding.
	if _, err := h.platform.ListRegisteredServices(connecttest.ClientRequest(ctx, bearer(&iamv1.ListRegisteredServicesRequest{}, operatorToken))); err != nil {
		t.Fatalf("ListRegisteredServices as Operator: %v, want allowed", err)
	}
}
