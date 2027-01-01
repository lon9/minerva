// This file exercises docs/todo/cli-sdk-implementation-todo.md Phase 6's E2E
// flow end to end: `minerva auth login` (Hydra's device authorization grant,
// with IAM Admin's approval pages, ADR-0166) -> `minerva iam
// service-accounts create` (over real gRPC) -> `minerva auth login
// --service-account-key`. Only Google is mocked; everything else (Hydra,
// Postgres, Valkey, the actual minerva CLI binary) is real, following the
// same "real-Hydra E2E" pattern as iam_login_flow_test.go.
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// alwaysAllowChecker satisfies admin.Server's unexported permissionChecker
// interface (the same shape as iamAuthzServiceAdapter's real
// authz.Service-backed one in web_console_test.go). This flow's own focus
// is the device-login -> CLI -> ServiceAccount-creation mechanics
// (see this file's header comment), not RBAC semantics - unlike
// web_console_test.go, nothing here seeds a real RoleBinding for the
// logged-in user on deviceE2ESAProjectID, so a real authz.Service would
// deny every call. requirePermission (services/iam/admin/connect_server.go)
// calls this unconditionally once a principal is resolved - passing nil
// here (as this harness did before ForwardAuth was wired in) panics on the
// first guarded RPC.
type alwaysAllowChecker struct{}

func (alwaysAllowChecker) CheckPermission(context.Context, *iamv1.CheckPermissionRequest, ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	return &iamv1.CheckPermissionResponse{Allowed: true}, nil
}

// ListEffectivePermissions is unused: no delegation check runs here.
func (alwaysAllowChecker) ListEffectivePermissions(context.Context, *iamv1.ListEffectivePermissionsRequest, ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error) {
	return &iamv1.ListEffectivePermissionsResponse{}, nil
}

const (
	deviceE2EGoogleSubject = "google-subject-device-e2e-1"
	deviceE2EGoogleEmail   = "device-e2e-user@example.com"
	deviceE2ECLIClientID   = "minerva-cli"
	deviceE2ESAProjectID   = "00000000-0000-0000-0000-0000000000e3"
	deviceE2ESAName        = "e2e-device-flow-sa"
)

// TestCLIDeviceLoginToServiceAccountLifecycle drives the actual minerva CLI
// binary through: device-flow user login (ADR-0166, against a real Hydra
// container) -> creating a ServiceAccount over real gRPC -> logging
// in again as that ServiceAccount. Building and exec'ing the real binary
// (rather than calling cobra commands in-process) exercises the actual
// distributable artifact, docs/todo/cli-sdk-implementation-todo.md Phase 6's
// goal.
func TestCLIDeviceLoginToServiceAccountLifecycle(t *testing.T) {
	ctx := context.Background()

	pool := dbtest.NewPostgres(t)
	valkeyClient := dbtest.NewValkey(t)
	userRepo := repo.NewUserRepository(pool)
	serviceAccountRepo := repo.NewServiceAccountRepository(pool)
	effectivePermsCache := cache.NewEffectivePermissionsCache(valkeyClient)

	google := newMockGoogleServer(t, deviceE2EGoogleSubject, deviceE2EGoogleEmail)

	iamAdminPort := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", iamAdminPort)
	tokenHookURL := hydraTokenHookURL(iamAdminPort)

	hydra := startHydra(t, ctx, tokenHookURL, iamAdminBaseURL, "")

	hydraClient := &hydralogin.HydraClient{AdminURL: hydra.AdminBaseURL}
	if err := hydraClient.RegisterCLIClient(ctx, deviceE2ECLIClientID); err != nil {
		t.Fatalf("register cli client: %v", err)
	}

	startIAMAdminWithDeviceGrant(t, iamAdminPort, hydra, google, userRepo, serviceAccountRepo, repo.NewPlatformOperatorRepository(pool), repo.NewTrustedSystemServiceRepository(pool), effectivePermsCache, hydraClient)

	binPath := buildMinervaBinary(t)
	cliHomeDir := t.TempDir()
	cliEnv := append(os.Environ(), "XDG_CONFIG_HOME="+cliHomeDir)

	// --- Step 1: `minerva config profiles create --url` (IMP-46: the
	// connection settings come from IAM Admin's /iam/device/config), then
	// `minerva auth login` (device flow) ---
	runMinerva(t, binPath, cliEnv, "config", "profiles", "create", "default", "--url", iamAdminBaseURL)
	login := startDeviceLoginAndCaptureCode(t, binPath, cliEnv, iamAdminBaseURL)
	driveDeviceVerifyFlow(t, login.verificationURL)
	waitForDeviceLoginToFinish(t, login)

	// --- Step 2: `iam service-accounts create` ---
	createOut := runMinerva(t, binPath, cliEnv, "iam", "service-accounts", "create",
		"--project", deviceE2ESAProjectID, "--name", deviceE2ESAName,
	)
	saClientID, saClientSecret := parseServiceAccountKey(t, createOut)

	// --- Step 3: `minerva auth login --service-account-key` ---
	keyFile := filepath.Join(t.TempDir(), "sa-key.json")
	keyJSON := fmt.Sprintf(`{"client_id":%q,"client_secret":%q}`, saClientID, saClientSecret)
	if err := os.WriteFile(keyFile, []byte(keyJSON), 0o600); err != nil {
		t.Fatalf("write service account key file: %v", err)
	}
	runMinerva(t, binPath, cliEnv, "config", "profiles", "create", "service-account", "--url", iamAdminBaseURL)
	saLoginOut := runMinerva(t, binPath, cliEnv, "auth", "login",
		"--profile", "service-account",
		"--service-account-key", keyFile,
	)
	if !strings.Contains(saLoginOut, "Logged in as service account") {
		t.Fatalf("service account login output = %q, want it to report success", saLoginOut)
	}
}

// buildMinervaBinary compiles cli/cmd/minerva once for this test, returning
// the built binary's path.
func buildMinervaBinary(t *testing.T) string {
	t.Helper()
	binPath := filepath.Join(t.TempDir(), "minerva")
	cmd := exec.Command("go", "build", "-o", binPath, "./cli/cmd/minerva")
	cmd.Dir = ".."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build minerva binary: %v\n%s", err, out)
	}
	return binPath
}

// runMinerva runs the built binary with args to completion and returns its
// combined stdout+stderr, failing the test if it exits non-zero.
func runMinerva(t *testing.T, binPath string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("minerva %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

var verificationLinePattern = regexp.MustCompile(`open (\S+)`)

// pendingDeviceLogin is the still-running `minerva auth login` process
// startDeviceLoginAndCaptureCode leaves polling in the background;
// waitForDeviceLoginToFinish rejoins it once the browser leg is done.
type pendingDeviceLogin struct {
	verificationURL string
	done            chan error
	stdout          *bytes.Buffer
	stderr          *bytes.Buffer
}

// startDeviceLoginAndCaptureCode starts `minerva auth login` in the
// background (it blocks polling until the browser leg completes) and reads
// its first line of output to recover the verification URL the CLI prints
// (RFC 8628 §3.3).
func startDeviceLoginAndCaptureCode(t *testing.T, binPath string, env []string, iamAdminBaseURL string) *pendingDeviceLogin {
	t.Helper()

	cmd := exec.Command(binPath, "auth", "login")
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start `minerva auth login`: %v", err)
	}

	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read `minerva auth login`'s first output line: %v (stderr so far: %s)", err, stderrBuf.String())
	}
	m := verificationLinePattern.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("first output line %q does not contain a verification URL", line)
	}

	u, err := url.Parse(m[1])
	if err != nil {
		t.Fatalf("parse verification URL %q: %v", m[1], err)
	}
	if u.Query().Get("user_code") == "" {
		t.Fatalf("verification URL %q has no user_code", m[1])
	}

	var rest bytes.Buffer
	doneCh := make(chan error, 1)
	go func() {
		io.Copy(&rest, reader)
		doneCh <- cmd.Wait()
	}()

	return &pendingDeviceLogin{verificationURL: m[1], done: doneCh, stdout: &rest, stderr: &stderrBuf}
}

func waitForDeviceLoginToFinish(t *testing.T, p *pendingDeviceLogin) {
	t.Helper()
	select {
	case err := <-p.done:
		if err != nil {
			t.Fatalf("`minerva auth login` exited with error: %v\nstdout: %s\nstderr: %s", err, p.stdout.String(), p.stderr.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for `minerva auth login` to finish polling")
	}
	if !strings.Contains(p.stdout.String(), "Logged in") {
		t.Fatalf("`minerva auth login` stdout = %q, want it to report success", p.stdout.String())
	}
}

// driveDeviceVerifyFlow plays the browser's role: open the URL the CLI
// printed, submit the code on IAM Admin's page, sign in through the same
// login handlers as any other login, and allow the request on the
// confirmation page.
func driveDeviceVerifyFlow(t *testing.T, verificationURL string) {
	t.Helper()
	client := newBrowser(t)
	userCode := requireQueryParam(t, verificationURL, "user_code")

	// Hydra sends the browser to IAM Admin's page; loading it grants nothing.
	entryPage := redirectLocation(t, client, verificationURL, "GET Hydra /oauth2/device/verify")
	entry := fetchHiddenFields(t, client, entryPage)
	action := strings.SplitN(entryPage, "?", 2)[0]
	resumeURL := postFormRedirectLocation(t, client, action, url.Values{
		"device_challenge": {entry["device_challenge"]}, "csrf_token": {entry["csrf_token"]}, "user_code": {userCode},
	}, "POST /iam/device/verify")

	// The rest of the chain is bound to this browser by Hydra's cookies.
	stolen, err := newBrowser(t).Get(resumeURL)
	if err != nil {
		t.Fatalf("replay the resume URL: %v", err)
	}
	stolen.Body.Close()
	if loc := stolen.Header.Get("Location"); strings.Contains(loc, "login_challenge") {
		t.Fatalf("another browser could resume the sign-in: %s", loc)
	}

	loginURL := redirectLocation(t, client, resumeURL, "resume after the code")
	idpAuthorizeURL := redirectLocation(t, client, loginURL, "GET /iam/login")
	callbackURL := redirectLocation(t, client, idpAuthorizeURL, "mock IdP authorize")
	loginVerifierURL := redirectLocation(t, client, callbackURL, "GET /iam/login/callback")
	consentURL := redirectLocation(t, client, loginVerifierURL, "resume after login accepted")

	consent := fetchHiddenFields(t, client, consentURL)
	consentAction := strings.SplitN(consentURL, "?", 2)[0]
	consentVerifierURL := postFormRedirectLocation(t, client, consentAction, url.Values{
		"consent_challenge": {consent["consent_challenge"]}, "confirm_token": {consent["confirm_token"]}, "access": {"allow"},
	}, "POST /iam/consent")
	doneURL := redirectLocation(t, client, consentVerifierURL, "resume after consent")
	if !strings.Contains(doneURL, "/iam/device/done") {
		t.Fatalf("the sign-in ended at %s, want the done page", doneURL)
	}
}

// newBrowser is an HTTP client with its own cookies that stops at redirects.
func newBrowser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// fetchHiddenFields GETs target with client (so cookies land in its jar) and
// returns the hidden <input>s of the 200 HTML response.
func fetchHiddenFields(t *testing.T, client *http.Client, target string) map[string]string {
	t.Helper()
	resp, err := client.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status = %d, body: %s", target, resp.StatusCode, body)
	}
	fields := map[string]string{}
	for _, m := range regexp.MustCompile(`type="hidden" name="(\w+)" value="([^"]*)"`).FindAllSubmatch(body, -1) {
		fields[string(m[1])] = html.UnescapeString(string(m[2]))
	}
	return fields
}

// parseServiceAccountKey extracts client_id/client_secret from `minerva iam
// service-accounts create`'s plain-text output
// (cli/pkg/iam/serviceaccounts.go's "client_id:     %s"/"client_secret:
// %s" lines).
func parseServiceAccountKey(t *testing.T, out string) (clientID, clientSecret string) {
	t.Helper()
	for line := range strings.SplitSeq(out, "\n") {
		if v, ok := strings.CutPrefix(line, "client_id:"); ok {
			clientID = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "client_secret:"); ok {
			clientSecret = strings.TrimSpace(v)
		}
	}
	if clientID == "" || clientSecret == "" {
		t.Fatalf("could not parse client_id/client_secret from output: %q", out)
	}
	return clientID, clientSecret
}

// startIAMAdminWithDeviceGrant wires IAM Admin's real HTTP surface exactly
// as cmd/iam-admin/main.go does (login/consent/token-hook/device-grant
// handlers, plus the real Connect-based IamAdminService, h2c-wrapped so a
// real gRPC client can reach it), bound to port. Group/Role/AccessRequest
// RPCs are wired with nil repos - this test never calls them, only
// User/ServiceAccount - mirroring how other RPC surfaces are safe to leave
// unexercised in a focused E2E test.
func startIAMAdminWithDeviceGrant(
	t *testing.T, port int, hydra hydraEndpoints, google loginIdP,
	users *repo.UserRepository, serviceAccounts *repo.ServiceAccountRepository,
	platformOperators *repo.PlatformOperatorRepository, trustedSystemServices *repo.TrustedSystemServiceRepository,
	effectivePermsCache *cache.EffectivePermissionsCache,
	hydraClient *hydralogin.HydraClient,
) {
	t.Helper()
	ctx := context.Background()
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	providers, loginState := google.loginWiring(t, "device-e2e-web-login", iamAdminBaseURL+"/iam/login/callback")

	roleBindingService := admin.NewRoleBindingService(nil, effectivePermsCache)
	adminServer := admin.NewServer(
		admin.NewUserService(users),
		admin.NewServiceAccountService(serviceAccounts, hydraClient),
		admin.NewGroupService(nil, effectivePermsCache),
		admin.NewGroupMembershipService(nil, effectivePermsCache),
		admin.NewCustomRoleService(nil, nil, effectivePermsCache),
		roleBindingService,
		nil,
		admin.NewAccessRequestService(nil, roleBindingService),
		alwaysAllowChecker{},
	)
	adminServicePath, adminServiceHandler := serveHandler(iamv1connect.RegisterIamAdminServiceHandler, adminServer)

	// admin.Server's RPC handlers trust X-Minerva-Principal-Type/Id headers
	// rather than verifying the bearer token themselves - in production
	// that's Traefik's ForwardAuth middleware's job, applied in front of
	// IamAdminService. This harness has no Traefik, so forwardAuthMiddleware
	// stands in for it (same pattern web_console_test.go and
	// startIAMAdminForOperatorE2E use) - same audience-disabled verifier
	// too, since neither the CLI nor
	// login.ts asks for one.
	accessTokenVerifier, err := forwardauth.NewJWKSVerifier(ctx, hydra.PublicBaseURL+"/.well-known/jwks.json", hydra.Issuer, "")
	if err != nil {
		t.Fatalf("build forwardauth verifier: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /iam/login", &hydralogin.LoginHandler{Hydra: hydraClient, Providers: providers, State: loginState})
	mux.Handle("GET /iam/login/callback", &hydralogin.CallbackHandler{Hydra: hydraClient, Providers: providers, State: loginState, Users: users})
	mux.Handle("/iam/consent", &hydralogin.ConsentHandler{Hydra: hydraClient, FirstPartyClients: []string{deviceE2ECLIClientID}, Accounts: users})
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{Accounts: serviceAccounts, Operators: platformOperators, TrustedServices: trustedSystemServices})
	mux.Handle(adminServicePath, forwardAuthMiddleware(accessTokenVerifier, adminServiceHandler))

	mountDevicePages(mux, hydraClient, &hydralogin.DeviceConfigHandler{
		ClientID: deviceE2ECLIClientID, HydraPublicURL: hydra.PublicBaseURL, Endpoint: fmt.Sprintf("127.0.0.1:%d", port),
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
	waitForHTTP(t, iamAdminBaseURL+"/iam/device/done")
}

// mountDevicePages serves the device grant's pages as cmd/iam-admin does.
func mountDevicePages(mux *http.ServeMux, hydraClient *hydralogin.HydraClient, config *hydralogin.DeviceConfigHandler) {
	mux.Handle("/iam/device/verify", &hydralogin.DeviceVerifyHandler{Hydra: hydraClient})
	mux.Handle("GET /iam/device/done", hydralogin.DeviceDoneHandler{})
	mux.Handle("GET /iam/device/config", config)
}
