// This file backs the Web Console's browser-driven E2E suite
// (web/e2e/tests/console-flow.spec.ts, docs/todo/web-console-implementation-todo.md
// Phase 6, docs/todo/project-service-implementation-todo.md Phase 6): it is
// Playwright's "webServer" - a real Postgres/Valkey/Hydra stack
// (testcontainers-go, same as iam_login_flow_test.go; Project Service gets
// its own separate Postgres, db/project/dbtest) plus IAM Admin's and
// Project Service's actual production HTTP surfaces (login/consent/logout/
// token-hook/Connect handlers, exactly as cmd/iam-admin/main.go and
// cmd/project-admin/main.go wire them) and the real web/console production
// build served same-origin with SPA fallback (mirroring
// deploy/images/web-console/nginx.conf's try_files behavior). Only Google is
// mocked, for the same reason as the rest of this package: real Google
// credentials aren't available here.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	organizationdbtest "github.com/lon9/minerva/db/organization/dbtest"
	"github.com/lon9/minerva/db/organizationrepo"
	projectdbtest "github.com/lon9/minerva/db/project/dbtest"
	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/organization"
	"github.com/lon9/minerva/services/project"
)

const (
	webConsoleE2EGoogleSubject  = "google-subject-web-console-e2e-1"
	webConsoleE2EGoogleEmail    = "web-console-e2e-user@example.com"
	webConsoleE2EHydraClientID  = "web-console-e2e"
	webConsoleE2EDefaultPort    = 4180
	webConsoleE2EMaxServeUptime = 30 * time.Minute
	// webConsoleE2ERoleName must match seedWebConsoleE2ERole's created
	// role - exposed via webConsoleE2EFixtures.RoleName so the Playwright
	// suite can assert the Role Bindings table (which resolves roleId to
	// this display name via ListRoles, web/console/src/features/iam/
	// role-bindings.tsx's roleNameById) shows the right binding without
	// hardcoding this string in two places.
	webConsoleE2ERoleName = "e2e-web-console-role"

	// webConsoleE2EOrganizationName must match console-flow.spec.ts's own
	// copy exactly - the fixture Organization this harness seeds (below) via
	// the real Organization Service's CreateOrganization, with the browser's
	// own logged-in principal as its owner member, so the sidebar
	// OrganizationSwitcher (fed by ListOrganizations, ADR-0058's
	// self-contained membership) has a real option for Playwright to select
	// before creating a Project.
	webConsoleE2EOrganizationName = "e2e-web-console-org"

	// webConsoleE2ETrustedProjectServiceClientID stands in for Project
	// Service's own ServiceAccount hydra_client_id: this harness has no real
	// cmd/project-admin process dialing Hydra for a Client Credentials
	// Grant, so projectServiceIAMPlatformAdminAdapter authenticates its
	// in-process IamPlatformAdminService calls as a ServiceAccount seeded
	// with this value and registered in trusted_system_services (ADR-0025).
	// No longer load-bearing for the trust decision itself (ADR-0025's
	// IsTrustedSystemService checks the registry by service_account_id, not
	// hydra_client_id), kept only because a real ServiceAccount does have
	// one.
	webConsoleE2ETrustedProjectServiceClientID = "web-console-e2e-project-service"
)

// webConsoleE2EFixtures is served over HTTP (GET /__e2e_fixtures__, not a
// route any real deployment exposes) rather than written to a shared file,
// so Playwright only needs to know this harness's fixed base URL - not a
// filesystem path shared between the Node and Go processes - to learn the
// projectId/roleId this run seeded into real Postgres.
type webConsoleE2EFixtures struct {
	ProjectID string `json:"projectId"`
	RoleID    string `json:"roleId"`
	// RoleName is webConsoleE2ERoleName, exposed alongside RoleID because
	// the Role Bindings table displays roleNameById.get(binding.roleId) -
	// the role's name, not its id (web/console/src/features/iam/
	// role-bindings.tsx) - Playwright must assert against this name to
	// find/verify the row it just created.
	RoleName string `json:"roleName"`
	// OwnerRoleID is the real "strategos" basic role's id (SeedIAMPermissions),
	// the same role Project Service's CreateProject grants a new project's
	// creator (ADR-0031's GrantProjectAdminRole) - Playwright's
	// create-project flow asserts the RoleBinding it sees on the Role
	// Bindings screen carries this exact role id, not just that some
	// binding exists.
	OwnerRoleID string `json:"ownerRoleId"`
	// OwnerRoleName is ownerRole.Name ("strategos"), the same display-name
	// reasoning as RoleName above.
	OwnerRoleName string `json:"ownerRoleName"`
	// DeletingProjects are Projects left in DELETING with a FAILED task
	// (seedFailedDeletionProjects) for the Operator Console spec: one for the
	// retry flow and one for the skip flow, so each spec starts from FAILED.
	DeletingProjects []webConsoleE2EDeletingProject `json:"deletingProjects"`
}

// TestServeWebConsoleForPlaywright is not a normal assertion-driven test -
// it starts the real stack described above and then blocks until
// Playwright (or a developer running this manually) terminates it, so that
// t.Cleanup's container teardowns only run on shutdown. Left to run
// unconditionally it would hang every `go test ./e2e/...` invocation
// forever, so it no-ops unless MINERVA_E2E_SERVE=1 is set - see
// web/e2e/README.md for how playwright.config.ts's webServer invokes it.
func TestServeWebConsoleForPlaywright(t *testing.T) {
	if os.Getenv("MINERVA_E2E_SERVE") != "1" {
		t.Skip("set MINERVA_E2E_SERVE=1 to run this as Playwright's webServer (see web/e2e/README.md)")
	}
	ctx := context.Background()

	distDir := os.Getenv("MINERVA_E2E_WEB_CONSOLE_DIST")
	if distDir == "" {
		t.Fatal("MINERVA_E2E_WEB_CONSOLE_DIST must point at web/console's built dist/ directory (run pnpm --filter @minerva/web-console build first)")
	}
	port := webConsoleE2EDefaultPort
	if raw := os.Getenv("MINERVA_E2E_PORT"); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("parse MINERVA_E2E_PORT=%q: %v", raw, err)
		}
		port = p
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	// The Operator Console is optional: without its dist the harness serves
	// the Tenant Console only, as before.
	operatorDistDir := os.Getenv("MINERVA_E2E_OPERATOR_CONSOLE_DIST")
	operatorPort := operatorConsoleE2EDefaultPort
	if raw := os.Getenv("MINERVA_E2E_OPERATOR_PORT"); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("parse MINERVA_E2E_OPERATOR_PORT=%q: %v", raw, err)
		}
		operatorPort = p
	}
	operatorBaseURL := fmt.Sprintf("http://127.0.0.1:%d", operatorPort)
	corsOrigins := baseURL
	if operatorDistDir != "" {
		corsOrigins += "," + operatorBaseURL
	}

	pool := dbtest.NewPostgres(t)
	valkeyClient := dbtest.NewValkey(t)

	permRepo := repo.NewPermissionRepository(pool)
	roleRepo := repo.NewRoleRepository(pool)
	roleBindingRepo := repo.NewRoleBindingRepository(pool)
	groupRepo := repo.NewGroupRepository(pool)
	userRepo := repo.NewUserRepository(pool)
	serviceAccountRepo := repo.NewServiceAccountRepository(pool)
	accessRequestRepo := repo.NewProjectAccessRequestRepository(pool)
	effectivePermsCache := cache.NewEffectivePermissionsCache(valkeyClient)

	roleID := seedWebConsoleE2ERole(t, ctx, permRepo, roleRepo)

	// Project Service (project-service-design.md 4章/6章) has its own,
	// separate Postgres instance from IAM's - db/project/dbtest.NewPostgres
	// starts and migrates a second disposable container rather than reusing
	// pool above.
	projectPool := projectdbtest.NewPostgres(t)
	projectRepo := projectrepo.NewProjectRepository(projectPool)
	environmentRepo := projectrepo.NewEnvironmentRepository(projectPool)

	// Organization Service (organization-service-design.md 2章) also gets its
	// own, separate Postgres instance, db/organization/dbtest - a real
	// service, not a stand-in, since (unlike Project Service's dependency on
	// it below) the web console's OrganizationSwitcher/ProjectList screens
	// call OrganizationService's own Connect handler directly over HTTP.
	organizationPool := organizationdbtest.NewPostgres(t)
	organizationRepo := organizationrepo.NewOrganizationRepository(organizationPool)
	organizationMemberRepo := organizationrepo.NewMemberRepository(organizationPool)

	// Seeds the real "owner"/"editor"/"viewer" basic roles (including
	// Project Service's own project.* permission_keys - the same combined
	// job cmd/iam-admin --seed-iam-permissions runs, docs/todo/project-service-implementation-todo.md's
	// "known gap") rather than this harness's own ad-hoc role, so the
	// RoleBinding Project Service's CreateProject grants a new project's
	// creator (ADR-0025) is the real Owner role, and the Playwright flow can
	// assert against its actual id (SeedIAMPermissions returns it directly).
	catalog := admin.NewCatalogService(permRepo, roleRepo)
	ownerRole, err := admin.SeedIAMPermissions(ctx, catalog)
	if err != nil {
		t.Fatalf("seed iam permissions: %v", err)
	}
	// Mirrors production's InitializeServiceCatalog (ADR-0029) pulling
	// Project Service's own catalog via ServiceOperatorService.DescribeCatalog -
	// done in-process here since this harness has no real second
	// cmd/project-admin process to dial.
	if err := catalog.RegisterCatalog(ctx, "project", project.PermissionSpecs, nil); err != nil {
		t.Fatalf("register project service catalog: %v", err)
	}

	// The trusted ServiceAccount ADR-0025's requireTrustedSystemService guard
	// (shared by GrantRoleToServiceGroup and ADR-0031's GrantProjectAdminRole)
	// looks for (checking trusted_system_services
	// by service_account_id) - this harness's stand-in for
	// cmd/project-admin's own Hydra Client Credentials Grant identity, since
	// there is no real project-admin process here to provision one. Its own
	// "home" project_id is the fixed internal-Project id ADR-0025 Decision 1
	// seeds (db/project/migrations/000003) - IAM's ServiceAccount table has
	// no foreign key to Project Service's projects table (db/project's own
	// doc comment: "sharing IAM's project_id values only as opaque
	// strings"), so nothing here depends on that row actually existing in
	// this harness's separate Project Service Postgres.
	trustedProjectServiceAccountID, err := serviceAccountRepo.Create(ctx, "00000000-0000-0000-0000-000000000000", "e2e-project-service")
	if err != nil {
		t.Fatalf("create trusted project service account: %v", err)
	}
	if err := serviceAccountRepo.SetHydraClientID(ctx, trustedProjectServiceAccountID, webConsoleE2ETrustedProjectServiceClientID); err != nil {
		t.Fatalf("set trusted project service hydra client id: %v", err)
	}

	// operatorUserID doubles as both the eventual browser-login principal
	// (used further below to own the seeded fixture Project) and, here, the
	// human Operator of record who registers the trusted ServiceAccount
	// (trusted_system_services.granted_by, ADR-0025) - resolved once,
	// upfront, since both uses need the same real user row.
	operatorUserID, err := userRepo.FindOrCreateByExternalIdentity(ctx, "google", webConsoleE2EGoogleSubject, webConsoleE2EGoogleEmail)
	if err != nil {
		t.Fatalf("resolve web console e2e operator user: %v", err)
	}

	// Registering directly via the repository (rather than
	// PlatformServer.RegisterTrustedSystemService, which would need
	// ForwardAuth headers this harness has no reason to fabricate here) is
	// fine: the SA above was just created, so the existence check
	// admin.TrustedSystemServiceService.Register would otherwise perform is
	// already guaranteed to pass.
	trustedSystemServiceRepo := repo.NewTrustedSystemServiceRepository(pool)
	if err := trustedSystemServiceRepo.Register(ctx, trustedProjectServiceAccountID, operatorUserID, "", "", ""); err != nil {
		t.Fatalf("register trusted project service account: %v", err)
	}

	authzSvc := iamauthz.NewService(roleBindingRepo, groupRepo, roleRepo, permRepo)

	google := newMockGoogleServer(t, webConsoleE2EGoogleSubject, webConsoleE2EGoogleEmail)

	// Hydra calls the token hook from inside its own container (see
	// iam_login_flow_test.go's identical comment on tokenHookURL).
	tokenHookURL := hydraTokenHookURL(port)
	hydra := startHydra(t, ctx, tokenHookURL, baseURL, corsOrigins)

	hydraClient := &hydralogin.HydraClient{AdminURL: hydra.AdminBaseURL}
	if err := hydraClient.RegisterPublicClient(
		ctx, webConsoleE2EHydraClientID, "Web Console",
		[]string{baseURL + "/auth/callback"},
		[]string{baseURL + "/login"},
	); err != nil {
		t.Fatalf("register web console public hydra client: %v", err)
	}
	if operatorDistDir != "" {
		if err := hydraClient.RegisterPublicClient(
			ctx, operatorConsoleE2EHydraClientID, "Operator Console",
			[]string{operatorBaseURL + "/auth/callback"},
			[]string{operatorBaseURL + "/login"},
		); err != nil {
			t.Fatalf("register operator console public hydra client: %v", err)
		}
	}

	providers, loginState := google.loginWiring(t, webConsoleE2EHydraClientID, baseURL+"/iam/login/callback")

	roleBindingService := admin.NewRoleBindingService(roleBindingRepo, effectivePermsCache)
	accessRequestService := admin.NewAccessRequestService(accessRequestRepo, roleBindingService)
	adminServer := admin.NewServer(
		admin.NewUserService(userRepo),
		admin.NewServiceAccountService(serviceAccountRepo, hydraClient),
		admin.NewGroupService(groupRepo, effectivePermsCache),
		admin.NewGroupMembershipService(groupRepo, effectivePermsCache),
		admin.NewCustomRoleService(roleRepo, permRepo, effectivePermsCache),
		roleBindingService,
		permRepo,
		accessRequestService,
		&iamAuthzServiceAdapter{svc: authzSvc},
		// ListUsers is scoped to an Organization's members, answered from the
		// real Organization Service database seeded below.
		admin.WithOrganizationMembers(organizationMemberDirectory{members: organizationMemberRepo}),
	)
	adminServicePath, adminServiceHandler := serveHandler(iamv1connect.RegisterIamAdminServiceHandler, adminServer)

	// platformServer's only role in this harness is GrantProjectAdminRole
	// (ADR-0031, which resolves "strategos" via this same catalog) - owners below
	// calls it in-process the same way projectServiceIAMPlatformAdminAdapter's
	// real counterpart (cmd/project-admin's Hydra-authenticated gRPC client)
	// calls it in production. The remaining constructor args
	// (accounts/access requests/operators) are unused by that one RPC but
	// still need concrete, non-nil values, since PlatformServer has no notion
	// of a "partially wired" instance.
	platformOperatorRepo := repo.NewPlatformOperatorRepository(pool)
	// The browser's own principal is a platform Operator, so the token hook
	// puts is_operator in its access token and the Operator Console's
	// RequireOperator gate (WhoAmI) lets it through.
	if err := platformOperatorRepo.Register(ctx, operatorUserID); err != nil {
		t.Fatalf("register web console e2e operator: %v", err)
	}
	platformServer := admin.NewPlatformServer(
		admin.NewCatalogService(permRepo, roleRepo),
		permRepo,
		admin.NewServiceAccountService(serviceAccountRepo, hydraClient),
		nil,
		"00000000-0000-0000-0000-000000000000",
		accessRequestService,
		admin.NewPlatformOperatorService(platformOperatorRepo, admin.NewUserService(userRepo)),
		admin.NewTrustedSystemServiceService(trustedSystemServiceRepo, admin.NewServiceAccountService(serviceAccountRepo, hydraClient), hydraClient),
		roleBindingService,
		admin.NewServiceGroupService(groupRepo, admin.NewGroupMembershipService(groupRepo, effectivePermsCache), "00000000-0000-0000-0000-000000000000"),
	)

	// Project Service's own in-process wiring (project-service-design.md
	// 2章: a single low-frequency CRUD process, unlike IAM's Admin/Authz
	// split). owners grants a new project's creator admin by calling
	// platformServer's GrantProjectAdminRole directly in-process,
	// authenticated as the trusted ServiceAccount registered above
	// (ADR-0025) - the same path cmd/project-admin's real
	// Hydra-authenticated call relies on in production. Unlike before
	// ADR-0031, no role id is passed in here - GrantProjectAdminRole
	// resolves IAM's "strategos" basic role by name itself.
	owners := project.NewIAMOwnerGranter(
		&projectServiceIAMPlatformAdminAdapter{platformServer: platformServer, trustedServiceAccountID: trustedProjectServiceAccountID},
	)
	// noOpCoreServiceEnabler stands in for the mandatory
	// project.CoreServiceEnabler CreateProject now calls for every new
	// Project (Notification Service's "iam.security.reviewer" grant): this
	// harness never registers a "notification" trusted system service, so
	// resolving its endpoint (project.NewIAMTrustedServiceEndpointResolver,
	// the way cmd/project-admin's real wiring does) would fail NotFound and
	// break every CreateProject call in this Playwright flow, which never
	// exercises Notification Service fan-out anyway.

	// Organization Service's own in-process wiring (self-contained
	// membership, ADR-0058 - unlike Project/IAM above it makes no outbound
	// call of its own). Seeded through the real CreateOrganization path
	// (not a hand-built row) so operatorUserID - the same principal the
	// browser logs in as - ends up a real owner member, exactly as
	// ListOrganizations' membership filter (organization_service.go)
	// requires to surface it to the OrganizationSwitcher. Built before
	// projectSvc below so its real (UUID) id can seed noOpOrganizationMembership,
	// keeping Project Service's own organization-membership stand-in
	// consistent with the Organization actually reachable over HTTP -
	// otherwise ListProjects' organizationID membership check
	// (project_service.go, ADR-0058 Decision 5) would reject every
	// organizationID the browser actually selects.
	orgSvc := organization.NewService(organizationRepo, organizationMemberRepo)
	orgMemberSvc := organization.NewMemberService(organizationMemberRepo)
	organizationServer := organization.NewServer(orgSvc, orgMemberSvc, project.InternalProjectID)
	organizationServicePath, organizationServiceHandler := serveHandler(organizationv1connect.RegisterOrganizationServiceHandler, organizationServer)
	fixtureOrganization, err := orgSvc.CreateOrganization(ctx, webConsoleE2EOrganizationName, operatorUserID, "")
	if err != nil {
		t.Fatalf("seed web console e2e fixture organization: %v", err)
	}

	projectSvc := project.NewService(projectRepo, owners, noOpCoreServiceEnabler{}, noOpOrganizationMembership{organizationID: fixtureOrganization.ID})
	// enablementService (ADR-0030) is wired for compile-time completeness -
	// this harness's Playwright flow never exercises EnableService, so
	// noOpServiceOperatorNotifier's NotifyProjectServiceEnabled is never
	// actually called.
	enablementService := project.NewServiceEnablementService(
		projectrepo.NewServiceEnablementRepository(projectPool),
		project.NewIAMTrustedServiceEndpointResolver(&projectServiceIAMPlatformAdminAdapter{platformServer: platformServer, trustedServiceAccountID: trustedProjectServiceAccountID}),
		noOpServiceOperatorNotifier{},
	)
	projectServer := project.NewServer(
		projectSvc,
		project.NewEnvironmentService(environmentRepo),
		enablementService,
		&iamAuthzServiceAdapter{svc: authzSvc},
	)
	projectServicePath, projectServiceHandler := serveHandler(projectv1connect.RegisterProjectServiceHandler, projectServer)

	// The Playwright flow logs in as webConsoleE2EGoogleEmail (operatorUserID,
	// already resolved above) and, once authenticated, exercises writes
	// across every screen (ServiceAccount/RoleBinding creation, Project
	// creation) that requirePermission now guards
	// (docs/todo/iam-implementation-todo.md "IAM Admin自身のRPCに認可チェックが
	// 一つも存在しない"). Seeding one real fixture Project through
	// projectSvc.CreateProject - the exact production path, not a hand-built
	// RoleBinding - both grants that Owner permission (ADR-0031's
	// GrantProjectAdminRole, exercised for real here) and gives
	// web/console's ProjectIdSelect (fed by ListProjects) an actual option
	// to select on every IAM screen that now uses it instead of a free-text
	// Project ID field.
	fixtureProject, err := projectSvc.CreateProject(ctx, "e2e-fixture-project", operatorUserID, fixtureOrganization.ID)
	if err != nil {
		t.Fatalf("seed web console e2e fixture project: %v", err)
	}

	// Operator Console (Phase 12): two Projects stuck in DELETING with storage
	// FAILED - one per spec, since retry/skip each consume the FAILED task -
	// served by the real ProjectPlatformAdminService below. cascadeRegistry
	// (project_deletion_cascade_test.go) supplies the dependency graph, standing
	// in for IAM's ListRegisteredServices.
	var deletingProjects []webConsoleE2EDeletingProject
	if operatorDistDir != "" {
		deletingProjects = seedFailedDeletionProjects(t, ctx, projectPool, fixtureOrganization.ID,
			"e2e-deleting-retry", "e2e-deleting-skip")
	}
	projectPlatformServer, err := project.NewPlatformServer(projectSvc, projectSvc,
		project.WithDeletionTaskOperator(projectrepo.NewDeletionTaskRepository(projectPool)),
		project.WithDeletionStatusReader(projectrepo.NewDeletionTaskRepository(projectPool), cascadeRegistry{}),
		project.WithDeletionSummaryReader(projectRepo),
	)
	if err != nil {
		t.Fatalf("build project platform server: %v", err)
	}
	projectPlatformPath, projectPlatformHandler := serveHandler(projectv1connect.RegisterProjectPlatformAdminServiceHandler, projectPlatformServer)
	iamPlatformPath, iamPlatformHandler := serveHandler(iamv1connect.RegisterIamPlatformAdminServiceHandler, platformServer)

	// admin.Server's RPC handlers trust X-Minerva-Principal-Type/Id headers
	// rather than verifying the bearer token themselves - in production
	// that verification is Traefik's ForwardAuth middleware's job
	// (deploy/helm/traefik/dynamic/routers.yml's minerva-forwardauth-chain), applied in
	// front of IamAdminService before the request ever reaches iam-admin.
	// This harness has no Traefik, so forwardAuthMiddleware stands in for
	// it using the same production forwardauth.Verifier/Handler. Audience
	// is empty because neither login.ts's authorize request nor
	// RegisterPublicClient's Hydra client registration currently requests/
	// allows one (jwt.WithAudience("") disables that check, matching an
	// unconfigured IAM_AUTHZ_JWT_AUDIENCE deployment).
	accessTokenVerifier, err := forwardauth.NewJWKSVerifier(ctx, hydra.PublicBaseURL+"/.well-known/jwks.json", hydra.Issuer, "")
	if err != nil {
		t.Fatalf("build forwardauth verifier: %v", err)
	}

	stagedDist := stageWebConsoleDist(t, distDir, baseURL, webConsoleE2EHydraClientID, hydra.PublicBaseURL)

	mux := http.NewServeMux()
	mux.Handle("GET /iam/login", &hydralogin.LoginHandler{Hydra: hydraClient, Providers: providers, State: loginState})
	mux.Handle("GET /iam/login/callback", &hydralogin.CallbackHandler{Hydra: hydraClient, Providers: providers, State: loginState, Users: userRepo})
	mux.Handle("GET /iam/consent", &hydralogin.ConsentHandler{
		Hydra:             hydraClient,
		FirstPartyClients: []string{webConsoleE2EHydraClientID, operatorConsoleE2EHydraClientID},
	})
	mux.Handle("GET /iam/logout", &hydralogin.LogoutHandler{Hydra: hydraClient})
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{
		Accounts: serviceAccountRepo, Operators: platformOperatorRepo, TrustedServices: trustedSystemServiceRepo,
	})
	mux.Handle(adminServicePath, forwardAuthMiddleware(accessTokenVerifier, adminServiceHandler))
	mux.Handle(projectServicePath, forwardAuthMiddleware(accessTokenVerifier, projectServiceHandler))
	mux.Handle(organizationServicePath, forwardAuthMiddleware(accessTokenVerifier, organizationServiceHandler))
	mux.Handle(iamPlatformPath, forwardAuthMiddleware(accessTokenVerifier, iamPlatformHandler))
	mux.Handle(projectPlatformPath, forwardAuthMiddleware(accessTokenVerifier, projectPlatformHandler))
	mux.HandleFunc("GET /__e2e_fixtures__", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(webConsoleE2EFixtures{
			ProjectID:        fixtureProject.ID,
			RoleID:           roleID,
			RoleName:         webConsoleE2ERoleName,
			OwnerRoleID:      ownerRole.ID,
			OwnerRoleName:    ownerRole.Name,
			DeletingProjects: deletingProjects,
		})
	})
	mux.Handle("/", spaFileServer(stagedDist))

	// Binding 127.0.0.1 only accepts loopback connections - Hydra's
	// token_hook POST arrives from the container's host.docker.internal
	// mapping, a different interface (the docker0 bridge gateway, an IPv4
	// address like 172.17.0.1, on Linux CI runners; an IPv6 host-gateway
	// address on Docker Desktop/WSL2), and gets refused there. An empty
	// host makes Go listen dual-stack on both families (bindv6only=0 is
	// the default), while still accepting 127.0.0.1 (used by
	// baseURL/waitForHTTP below).
	srv := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: mux, Protocols: h2cProtocols()}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			t.Logf("web console e2e server: %v", err)
		}
	}()
	t.Cleanup(func() { srv.Close() })

	// The Operator Console is a separate SPA on its own origin. It shares the
	// API handlers above (all same-origin from its point of view), while
	// login/consent/logout stay on baseURL, where Hydra's urls point.
	if operatorDistDir != "" {
		operatorMux := http.NewServeMux()
		for _, route := range []struct {
			path    string
			handler http.Handler
		}{
			{adminServicePath, adminServiceHandler},
			{projectServicePath, projectServiceHandler},
			{organizationServicePath, organizationServiceHandler},
			{iamPlatformPath, iamPlatformHandler},
			{projectPlatformPath, projectPlatformHandler},
		} {
			operatorMux.Handle(route.path, forwardAuthMiddleware(accessTokenVerifier, route.handler))
		}
		operatorMux.Handle("/", spaFileServer(stageOperatorConsoleDist(t, operatorDistDir, operatorBaseURL, hydra.PublicBaseURL)))
		operatorSrv := &http.Server{Addr: fmt.Sprintf(":%d", operatorPort), Handler: operatorMux, Protocols: h2cProtocols()}
		go func() {
			if err := operatorSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				t.Logf("operator console e2e server: %v", err)
			}
		}()
		t.Cleanup(func() { operatorSrv.Close() })
	}
	waitForHTTP(t, baseURL+"/__e2e_fixtures__")
	t.Logf("web console e2e harness ready at %s (projectId=%s roleId=%s ownerRoleId=%s)", baseURL, fixtureProject.ID, roleID, ownerRole.ID)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	select {
	case sig := <-sigCh:
		t.Logf("received %s, shutting down", sig)
	case <-time.After(webConsoleE2EMaxServeUptime):
		t.Log("max serve uptime elapsed, shutting down")
	}
}

// iamAuthzServiceAdapter satisfies admin.Server's permissionChecker
// interface (IamAuthzServiceClient.CheckPermission's exact shape) by
// calling *iamauthz.Service directly in-process, bypassing gRPC/Node Agent
// entirely - this harness has no Node Agent process, and the real
// authorization logic (Postgres-backed, design doc 6) is what this e2e test
// needs exercised, not the transport wrapping pkg/authz.Client adds.
type iamAuthzServiceAdapter struct {
	svc *iamauthz.Service
}

func (a *iamAuthzServiceAdapter) CheckPermission(ctx context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	allowed, err := a.svc.CheckPermission(ctx, in.GetProjectId(), e2ePrincipalFromProto(in.GetPrincipal()), in.GetPermissionKey())
	if err != nil {
		return nil, err
	}
	return &iamv1.CheckPermissionResponse{Allowed: allowed}, nil
}

func (a *iamAuthzServiceAdapter) ListEffectivePermissions(ctx context.Context, in *iamv1.ListEffectivePermissionsRequest, _ ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error) {
	granted, disabled, err := a.svc.ListEffectivePermissions(ctx, in.GetProjectId(), e2ePrincipalFromProto(in.GetPrincipal()))
	if err != nil {
		return nil, err
	}
	return &iamv1.ListEffectivePermissionsResponse{PermissionKeys: granted, ServiceDisabledPermissionKeys: disabled}, nil
}

// projectServiceIAMPlatformAdminAdapter satisfies services/project's
// iamRoleBindingClient interface (IAMOwnerGranter's dependency) the same
// in-process way iamAuthzServiceAdapter satisfies permissionChecker: by
// calling *admin.PlatformServer's GrantProjectAdminRole directly rather
// than over gRPC, since this harness has no real cmd/project-admin process
// to make that call for it. It authenticates as trustedServiceAccountID via
// the same X-Minerva-Principal-* headers Traefik's ForwardAuth would inject
// in production for cmd/project-admin's own Hydra Client Credentials Grant
// identity - never the browser caller's identity, which CreateProject
// already resolved and passed as ownerUserID. trustedServiceAccountID is
// registered in trusted_system_services (ADR-0025, done above), so the
// token hook would have put the trusted_system_service claim in its token
// (ADR-0049); the withTrustedServiceHeaders helper stands in for that claim here.
type projectServiceIAMPlatformAdminAdapter struct {
	platformServer          *admin.PlatformServer
	trustedServiceAccountID string
}

func withTrustedServiceHeaders[T any](req *T, serviceAccountID string) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, serviceAccountID)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func (a *projectServiceIAMPlatformAdminAdapter) GrantProjectAdminRole(ctx context.Context, in *iamv1.GrantProjectAdminRoleRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	req := withTrustedServiceHeaders(in, a.trustedServiceAccountID)
	resp, err := a.platformServer.GrantProjectAdminRole(connecttest.ServerContextFor(ctx, req), req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// GetTrustedSystemServiceByName (ADR-0029/0030) satisfies
// services/project's iamTrustedSystemServiceClient the same in-process way
// GrantProjectAdminRole above satisfies iamRoleBindingClient.
func (a *projectServiceIAMPlatformAdminAdapter) GetTrustedSystemServiceByName(ctx context.Context, in *iamv1.GetTrustedSystemServiceByNameRequest, _ ...grpc.CallOption) (*iamv1.TrustedSystemService, error) {
	req := withTrustedServiceHeaders(in, a.trustedServiceAccountID)
	resp, err := a.platformServer.GetTrustedSystemServiceByName(connecttest.ServerContextFor(ctx, req), req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// noOpServiceOperatorNotifier is a stand-in for project.ServiceOperatorNotifier
// (ADR-0030): this harness's Playwright flow never exercises EnableService,
// so NotifyProjectServiceEnabled is never actually called - it exists only
// so project.NewServer has a concrete, non-nil value to wire.
type noOpServiceOperatorNotifier struct{}

func (noOpServiceOperatorNotifier) NotifyProjectServiceEnabled(context.Context, string, string) error {
	return nil
}

// noOpCoreServiceEnabler is a stand-in for project.CoreServiceEnabler
// (Notification Service's mandatory per-project RoleBinding grant,
// CreateProject's own unconditional call): this harness never registers a
// "notification" trusted system service, so it exists only so
// project.NewService has a concrete, non-nil value to wire.
type noOpCoreServiceEnabler struct{}

func (noOpCoreServiceEnabler) NotifyProjectCreated(context.Context, string) error {
	return nil
}

// noOpOrganizationMembership is a stand-in for project.organizationMembership
// (OrganizationPlatformAdminService, ADR-0058 Decision 4/5): rather than
// having Project Service dial the real Organization Service registered
// elsewhere in this harness over HTTP, it reports every principal as a
// member of organizationID alone (the one real fixture Organization this
// harness seeds via orgSvc.CreateOrganization) and answers every
// CheckMembership check unconditionally true - organizationID must be the
// Organization's real id, not a hand-picked placeholder, or ListProjects'
// organizationID membership check (ADR-0058 Decision 5) would reject the
// browser's actual selection.
type noOpOrganizationMembership struct {
	organizationID string
}

func (n noOpOrganizationMembership) CheckMembership(context.Context, string, string) (bool, error) {
	return true, nil
}

func (n noOpOrganizationMembership) ListOrganizationIDsForPrincipal(context.Context, string) ([]string, error) {
	return []string{n.organizationID}, nil
}

// e2ePrincipalFromProto mirrors services/iam/admin's own unexported
// principalFromProto: an unrecognized/unspecified wire value defaults to
// PrincipalUser.
func e2ePrincipalFromProto(p *iamv1.Principal) rbac.Principal {
	principal := rbac.Principal{ID: p.GetPrincipalId()}
	switch p.GetPrincipalType() {
	case iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT:
		principal.Type = rbac.PrincipalServiceAccount
	case iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP:
		principal.Type = rbac.PrincipalGroup
	default:
		principal.Type = rbac.PrincipalUser
	}
	return principal
}

// seedWebConsoleE2ERole registers one catalog permission and a basic role
// granting it, so the Playwright suite's RoleBinding creation step has a
// real, pre-existing role id to select in the Role ID picker
// (web/console/src/features/iam/role-select.tsx, fed by ListRoles).
func seedWebConsoleE2ERole(t *testing.T, ctx context.Context, permRepo *repo.PermissionRepository, roleRepo *repo.RoleRepository) string {
	t.Helper()

	if _, err := permRepo.Create(ctx, "application", "application.deploy", 0, rbac.TierAdmin); err != nil {
		t.Fatalf("register permission: %v", err)
	}
	roleID, err := roleRepo.Create(ctx, repo.Role{
		Type:        "basic",
		Name:        webConsoleE2ERoleName,
		Permissions: rbac.NewPermissionSet().WithBit(0),
	})
	if err != nil {
		t.Fatalf("create role: %v", err)
	}
	return roleID
}

// stageWebConsoleDist copies distDir (web/console's `pnpm build` output)
// into a scratch directory and writes a runtime config.json there
// (ADR-0016's config.json + fetch mechanism, deploy/images/web-console/
// docker-entrypoint.d/40-generate-runtime-config.sh's Go-side equivalent
// for this harness), so the checked-in build artifact itself is never
// mutated by a test run.
func stageWebConsoleDist(t *testing.T, distDir, baseURL, hydraClientID, hydraPublicURL string) string {
	t.Helper()

	staged := t.TempDir()
	if err := copyDir(distDir, staged); err != nil {
		t.Fatalf("stage web console dist: %v", err)
	}

	config := map[string]string{
		"hydraPublicUrl": hydraPublicURL,
		"hydraClientId":  hydraClientID,
		"redirectUri":    baseURL + "/auth/callback",
		"apiBaseUrl":     "",
	}
	body, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal runtime config.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(staged, "config.json"), body, 0o644); err != nil {
		t.Fatalf("write runtime config.json: %v", err)
	}
	return staged
}

func copyDir(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read dir %s: %w", src, err)
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := os.MkdirAll(dstPath, 0o755); err != nil {
				return err
			}
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return fmt.Errorf("read %s: %w", srcPath, err)
		}
		if err := os.WriteFile(dstPath, data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", dstPath, err)
		}
	}
	return nil
}

// forwardedPrincipalHeaders is every header forwardauth.Handler may set,
// which Traefik strips from the client and copies from ForwardAuth's
// response (deploy/helm/traefik/dynamic/middlewares.yml).
var forwardedPrincipalHeaders = []string{
	forwardauth.HeaderPrincipalType,
	forwardauth.HeaderPrincipalID,
	forwardauth.HeaderPrincipalOperator,
	forwardauth.HeaderPrincipalTrustedSystemService,
	forwardauth.HeaderPrincipalServiceName,
	forwardauth.HeaderPrincipalClientID,
}

// forwardAuthMiddleware emulates Traefik's ForwardAuth middleware (see the
// comment where this is constructed): it runs the real
// forwardauth.Handler against a recorder to get the same verification
// decision and X-Minerva-Principal-* headers Traefik would inject, then
// copies them onto the actual request before calling next - reusing the
// production verification logic exactly rather than reimplementing it. Like
// Traefik (deploy/helm/traefik/dynamic/middlewares.yml), it first drops every such header
// the client sent, so a header ForwardAuth did not set for this caller (the
// operator flag, say) can never survive from the client.
func forwardAuthMiddleware(verifier *forwardauth.Verifier, next http.Handler) http.Handler {
	authHandler := &forwardauth.Handler{Verifier: verifier}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		authHandler.ServeHTTP(rec, r)
		if rec.Code != http.StatusOK {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		for _, h := range forwardedPrincipalHeaders {
			r.Header.Del(h)
			if v := rec.Header().Get(h); v != "" {
				r.Header.Set(h, v)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// spaFileServer serves distDir, falling back to index.html for any path
// that isn't an existing file - the same "unknown path -> index.html"
// requirement deploy/images/web-console/nginx.conf's try_files implements for the
// real deployment, needed here so the SPA's client-side routes (e.g.
// /iam/service-accounts) work on a direct browser navigation.
func spaFileServer(distDir string) http.Handler {
	fileServer := http.FileServer(http.Dir(distDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := filepath.Join(distDir, filepath.Clean(r.URL.Path))
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(distDir, "index.html"))
	})
}

// serveHandler registers impl on a connect v2 server behind interceptors and
// returns the path prefix of its service with an http.Handler serving it, the
// pair a v1 New...Handler returned, so a test can still put its own middleware
// in front of the service.
func serveHandler[H any](register func(*connect.Server, H), impl any, interceptors ...connect.ServerInterceptor) (string, http.Handler) {
	server := connect.NewServer(interceptors...)
	register(server, impl.(H))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	var prefix string
	for spec := range server.Specs() {
		prefix = spec.Procedure[:strings.LastIndex(spec.Procedure, "/")+1]
		break
	}
	return prefix, mux
}
