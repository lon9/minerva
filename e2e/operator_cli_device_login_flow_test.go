// This file exercises docs/todo/operator-cli-sdk-implementation-todo.md Phase 6's
// E2E flow end to end: `minerva-operator auth login` (the same device
// authorization grant as the tenant CLI, ADR-0166/ADR-0027) as the
// instance's IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL account -> automatic
// Platform Operator registration on that login (design doc 10.4) ->
// `minerva-operator bootstrap seed-iam-permissions` over a real RPC call to
// IamPlatformAdminService. Only Google is mocked; everything else (Hydra,
// Postgres, Valkey, the actual minerva-operator CLI binary) is real,
// following the same "real-Hydra E2E" pattern as
// cli_device_login_flow_test.go/iam_login_flow_test.go.
package e2e

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const (
	operatorE2EGoogleSubject          = "google-subject-operator-e2e-1"
	operatorE2EBootstrapOperatorEmail = "operator-e2e-bootstrap@example.com"
	operatorE2ECLIClientID            = "minerva-cli"
	operatorE2EPlaceholderProjectID   = "00000000-0000-0000-0000-000000000000"
)

// TestOperatorCLIDeviceLoginToSeedIAMPermissions drives the actual
// minerva-operator CLI binary through: device-flow login as the instance's
// configured bootstrap Operator email (auto-registering them as a Platform
// Operator on that same login, design doc 10.4) -> `bootstrap
// seed-iam-permissions` over a real gRPC call to IamPlatformAdminService,
// guarded by requireOperator (ADR-0024) exactly as production Traefik's
// ForwardAuth chain would guard it.
func TestOperatorCLIDeviceLoginToSeedIAMPermissions(t *testing.T) {
	ctx := context.Background()

	pool := dbtest.NewPostgres(t)
	valkeyClient := dbtest.NewValkey(t)
	userRepo := repo.NewUserRepository(pool)
	serviceAccountRepo := repo.NewServiceAccountRepository(pool)
	permissionRepo := repo.NewPermissionRepository(pool)
	roleRepo := repo.NewRoleRepository(pool)
	platformOperatorRepo := repo.NewPlatformOperatorRepository(pool)
	trustedSystemServiceRepo := repo.NewTrustedSystemServiceRepository(pool)
	effectivePermsCache := cache.NewEffectivePermissionsCache(valkeyClient)

	google := newMockGoogleServer(t, operatorE2EGoogleSubject, operatorE2EBootstrapOperatorEmail)

	iamAdminPort := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", iamAdminPort)
	tokenHookURL := hydraTokenHookURL(iamAdminPort)

	hydra := startHydra(t, ctx, tokenHookURL, iamAdminBaseURL, "")

	hydraClient := &hydralogin.HydraClient{AdminURL: hydra.AdminBaseURL}
	if err := hydraClient.RegisterCLIClient(ctx, operatorE2ECLIClientID); err != nil {
		t.Fatalf("register cli client: %v", err)
	}

	startIAMAdminForOperatorE2E(t, ctx, iamAdminPort, hydra, google, hydraClient,
		userRepo, serviceAccountRepo, permissionRepo, roleRepo, platformOperatorRepo, trustedSystemServiceRepo,
		effectivePermsCache,
	)

	binPath := buildMinervaOperatorBinary(t)
	cliHomeDir := t.TempDir()
	cliEnv := append(os.Environ(), "XDG_CONFIG_HOME="+cliHomeDir)

	// --- Step 1: `minerva-operator auth login` (device flow, as the
	// bootstrap Operator email) - reuses the exact same helpers
	// cli_device_login_flow_test.go uses for the tenant CLI, since
	// minerva-operator's `auth login` is the identical cli/pkg/authcmd
	// command tree (ADR-0027 Decision 2: no separate auth mechanism). ---
	runMinerva(t, binPath, cliEnv, "config", "profiles", "create", "default", "--url", iamAdminBaseURL)
	login := startDeviceLoginAndCaptureCode(t, binPath, cliEnv, iamAdminBaseURL)
	driveDeviceVerifyFlow(t, login.verificationURL)
	waitForDeviceLoginToFinish(t, login)

	// --- Step 2: `minerva-operator config profiles create` (endpoint is
	// this harness's single mux, standing in for Traefik's internal
	// entryPoint - see startIAMAdminForOperatorE2E) + `bootstrap
	// seed-iam-permissions` ---
	seedOut := runMinerva(t, binPath, cliEnv, "bootstrap", "seed-iam-permissions")
	if !strings.Contains(seedOut, "admin_role_id:") {
		t.Fatalf("bootstrap seed-iam-permissions output = %q, want it to print admin_role_id", seedOut)
	}
}

// buildMinervaOperatorBinary compiles cli-operator/cmd/minerva-operator once
// for this test, returning the built binary's path. Mirrors
// cli_device_login_flow_test.go's buildMinervaBinary.
func buildMinervaOperatorBinary(t *testing.T) string {
	t.Helper()
	binPath := filepath.Join(t.TempDir(), "minerva-operator")
	cmd := exec.Command("go", "build", "-o", binPath, "./cli-operator/cmd/minerva-operator")
	cmd.Dir = ".."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build minerva-operator binary: %v\n%s", err, out)
	}
	return binPath
}

// startIAMAdminForOperatorE2E wires the subset of IAM Admin's real HTTP
// surface this flow needs: the login/consent/token-hook/device-grant
// handlers (identical to startIAMAdminWithDeviceGrant), CallbackHandler
// configured with BootstrapOperatorEmail so the bootstrap Operator becomes
// one on login (design doc 10.4), and IamPlatformAdminService's Connect
// handler behind forwardAuthMiddleware - this harness has no Traefik, so
// forwardAuthMiddleware stands in for its ForwardAuth chain using the real
// production forwardauth.Verifier/Handler (same pattern
// web_console_test.go's own forwardAuthMiddleware use documents), which is
// exactly what requireOperator (ADR-0024) needs to identify the caller.
// IamAdminService itself is intentionally not wired - this flow never calls
// it, only IamPlatformAdminService.
func startIAMAdminForOperatorE2E(
	t *testing.T, ctx context.Context, port int, hydra hydraEndpoints, google loginIdP,
	hydraClient *hydralogin.HydraClient,
	users *repo.UserRepository, serviceAccounts *repo.ServiceAccountRepository,
	permissions *repo.PermissionRepository, roles *repo.RoleRepository,
	platformOperators *repo.PlatformOperatorRepository, trustedSystemServices *repo.TrustedSystemServiceRepository,
	effectivePermsCache *cache.EffectivePermissionsCache,
) {
	t.Helper()
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	providers, loginState := google.loginWiring(t, "operator-e2e-web-login", iamAdminBaseURL+"/iam/login/callback")

	roleBindingService := admin.NewRoleBindingService(nil, effectivePermsCache)
	accountsService := admin.NewServiceAccountService(serviceAccounts, hydraClient)
	platformServer := admin.NewPlatformServer(
		admin.NewCatalogService(permissions, roles),
		permissions,
		accountsService,
		nil,
		operatorE2EPlaceholderProjectID,
		admin.NewAccessRequestService(nil, roleBindingService),
		admin.NewPlatformOperatorService(platformOperators, admin.NewUserService(users)),
		admin.NewTrustedSystemServiceService(trustedSystemServices, accountsService, hydraClient),
		roleBindingService,
		// GrantRoleToServiceGroup is not exercised by this e2e test, so a
		// nil-repo instance is enough - mirrors roleBindingService's own nil
		// repo above.
		admin.NewServiceGroupService(nil, nil, operatorE2EPlaceholderProjectID),
	)
	platformServicePath, platformServiceHandler := serveHandler(iamv1connect.RegisterIamPlatformAdminServiceHandler, platformServer)

	// admin.SeedIAMPermissions et al. resolve the caller from the bearer
	// token's own JWT claims via forwardAuthMiddleware below, not from
	// anything minerva-operator sends directly - same audience-disabled
	// verifier web_console_test.go uses (neither the CLI
	// nor login.ts requests one).
	accessTokenVerifier, err := forwardauth.NewJWKSVerifier(ctx, hydra.PublicBaseURL+"/.well-known/jwks.json", hydra.Issuer, "")
	if err != nil {
		t.Fatalf("build forwardauth verifier: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /iam/login", &hydralogin.LoginHandler{Hydra: hydraClient, Providers: providers, State: loginState})
	mux.Handle("GET /iam/login/callback", &hydralogin.CallbackHandler{
		Hydra: hydraClient, Providers: providers, State: loginState, Users: users,
		Operators:              platformOperators,
		BootstrapOperatorEmail: operatorE2EBootstrapOperatorEmail,
	})
	mux.Handle("/iam/consent", &hydralogin.ConsentHandler{Hydra: hydraClient, FirstPartyClients: []string{operatorE2ECLIClientID}, Accounts: users})
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{Accounts: serviceAccounts, Operators: platformOperators, TrustedServices: trustedSystemServices})
	mux.Handle(platformServicePath, forwardAuthMiddleware(accessTokenVerifier, platformServiceHandler))

	mountDevicePages(mux, hydraClient, &hydralogin.DeviceConfigHandler{
		ClientID: operatorE2ECLIClientID, HydraPublicURL: hydra.PublicBaseURL, OperatorEndpoint: fmt.Sprintf("127.0.0.1:%d", port),
	})

	// Binding 127.0.0.1 only accepts loopback connections - Hydra's
	// token_hook POST arrives from the container's host.docker.internal
	// mapping, a different interface (the docker0 bridge gateway, an IPv4
	// address like 172.17.0.1, on Linux CI runners; an IPv6 host-gateway
	// address on Docker Desktop/WSL2), and gets refused there. An empty
	// host makes Go listen dual-stack on both families (bindv6only=0 is
	// the default), while still accepting 127.0.0.1 (used by
	// iamAdminBaseURL/waitForHTTP below).
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatalf("listen on iam-admin port %d: %v", port, err)
	}
	srv := &http.Server{Handler: mux, Protocols: h2cProtocols()}
	go srv.Serve(lis)
	t.Cleanup(func() { srv.Close() })
	waitForHTTP(t, iamAdminBaseURL+"/iam/consent")
}
