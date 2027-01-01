package e2e

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/dbtest"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
	iamauthz "github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const (
	actorTypeOperatorE2EBootstrapEmail = "actor-type-operator-e2e@example.com"
	actorTypeOperatorE2EProjectID      = "00000000-0000-0000-0000-0000000000a2"
)

// actorTypeOperatorAuditRecorder captures every event handed to it - the
// e2e's stand-in for the real audit-writer client, since what this test
// needs proven is what actor_type the tenant Server attributes, not delivery
// to ClickHouse (Phase 3's own coverage already exercises that).
type actorTypeOperatorAuditRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (r *actorTypeOperatorAuditRecorder) Record(_ context.Context, e auditlog.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *actorTypeOperatorAuditRecorder) all() []auditlog.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]auditlog.Event(nil), r.events...)
}

// TestServer_AuditedRPC_AttributesAPlatformOperatorActingThroughARealForwardAuthToken
// closes the one item docs/todo/audit-log-implementation-todo.md Phase 6 still
// lists open ("送信元サービス...呼び出し元のトークンにis_operator claimが
// あれば...actor_type='operator'で記録する"): services/iam/admin/audit_test.go's
// TestServer_AuditedRPCs_AttributeTheCallerByPrincipalType fabricates the
// X-Minerva-Principal-Operator header directly, which proves the Server's own
// logic but never that a real is_operator claim actually reaches that header.
// This test drives a genuine Hydra login for the bootstrap Operator (the
// same bootstrap-ordering guarantee platform_status_claims_test.go pins: the
// callback registers them as Operator before Hydra issues the very first
// token) through the production forwardauth.Verifier/Handler in front of the
// real tenant IamAdminService.Server, and checks the recorded event.
//
// Being an Operator is not by itself a grant (audit_test.go's own case is
// named "acting through a tenant role binding"): the Operator is given the
// real "strategos" role on a project via an ordinary RoleBinding first, so
// CreateGroup succeeds - and is recorded - on the strength of that binding,
// with is_operator only changing how the actor is attributed.
func TestServer_AuditedRPC_AttributesAPlatformOperatorActingThroughARealForwardAuthToken(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	valkeyClient := dbtest.NewValkey(t)

	permRepo := repo.NewPermissionRepository(pool)
	roleRepo := repo.NewRoleRepository(pool)
	roleBindingRepo := repo.NewRoleBindingRepository(pool)
	groupRepo := repo.NewGroupRepository(pool)
	userRepo := repo.NewUserRepository(pool)
	serviceAccountRepo := repo.NewServiceAccountRepository(pool)
	accessRequestRepo := repo.NewProjectAccessRequestRepository(pool)
	operatorRepo := repo.NewPlatformOperatorRepository(pool)
	trustedRepo := repo.NewTrustedSystemServiceRepository(pool)
	effectivePermsCache := cache.NewEffectivePermissionsCache(valkeyClient)

	catalog := admin.NewCatalogService(permRepo, roleRepo)
	adminRole, err := admin.SeedIAMPermissions(ctx, catalog)
	if err != nil {
		t.Fatalf("seed iam permissions: %v", err)
	}

	authzSvc := iamauthz.NewService(roleBindingRepo, groupRepo, roleRepo, permRepo)
	rec := &actorTypeOperatorAuditRecorder{}

	google := newMockGoogleServer(t, e2eGoogleSubject, actorTypeOperatorE2EBootstrapEmail)
	port := freePort(t)
	iamAdminBaseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	hydra := startHydra(t, ctx, hydraTokenHookURL(port), iamAdminBaseURL, "")
	registerHydraClient(t, hydra.AdminBaseURL)
	hydraClient := &hydralogin.HydraClient{AdminURL: hydra.AdminBaseURL}

	providers, loginState := google.loginWiring(t, e2eHydraClientID, iamAdminBaseURL+"/iam/login/callback")

	roleBindingService := admin.NewRoleBindingService(roleBindingRepo, effectivePermsCache)
	adminServer := admin.NewServer(
		admin.NewUserService(userRepo),
		admin.NewServiceAccountService(serviceAccountRepo, hydraClient),
		admin.NewGroupService(groupRepo, effectivePermsCache),
		admin.NewGroupMembershipService(groupRepo, effectivePermsCache),
		admin.NewCustomRoleService(roleRepo, permRepo, effectivePermsCache),
		roleBindingService,
		permRepo,
		admin.NewAccessRequestService(accessRequestRepo, roleBindingService),
		&iamAuthzServiceAdapter{svc: authzSvc},
		admin.WithAuditRecorder(rec),
	)
	adminPath, adminHandler := serveHandler(iamv1connect.RegisterIamAdminServiceHandler, adminServer)

	verifier, err := forwardauth.NewJWKSVerifier(ctx, hydra.PublicBaseURL+"/.well-known/jwks.json", hydra.Issuer, "")
	if err != nil {
		t.Fatalf("build forwardauth verifier: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /iam/login", &hydralogin.LoginHandler{Hydra: hydraClient, Providers: providers, State: loginState})
	mux.Handle("GET /iam/login/callback", &hydralogin.CallbackHandler{
		Hydra: hydraClient, Providers: providers, State: loginState, Users: userRepo,
		Operators: operatorRepo, BootstrapOperatorEmail: actorTypeOperatorE2EBootstrapEmail,
	})
	mux.Handle("GET /iam/consent", &hydralogin.ConsentHandler{Hydra: hydraClient, FirstPartyClients: []string{e2eHydraClientID}})
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{Accounts: serviceAccountRepo, Operators: operatorRepo, TrustedServices: trustedRepo})
	mux.Handle(adminPath, forwardAuthMiddleware(verifier, adminHandler))

	// Dual-stack listener: Hydra's token hook arrives via the container's
	// host forwarding, not on the loopback interface (see startIAMAdmin's
	// identical comment).
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatalf("listen on iam-admin port %d: %v", port, err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() { srv.Close() })
	waitForHTTP(t, iamAdminBaseURL+"/iam/consent")

	// Act: the bootstrap Operator logs in for real - their first token
	// already carries is_operator (ADR-0049 Risks: bootstrap ordering).
	tokens := driveLoginFlowTokens(t, hydra, iamAdminBaseURL, "openid")
	operatorUserID, _, err := userRepo.ResolveExternalIdentity(ctx, "google", e2eGoogleSubject, actorTypeOperatorE2EBootstrapEmail)
	if err != nil {
		t.Fatalf("resolve operator user: %v", err)
	}

	// The Operator is granted the real "strategos" role on the project through an
	// ordinary RoleBinding - being an Operator is orthogonal to being
	// permitted (audit_test.go's unit case makes the same point).
	if _, err := roleBindingService.Create(ctx, rbac.RoleBinding{
		ProjectID: actorTypeOperatorE2EProjectID,
		Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: operatorUserID},
		RoleID:    adminRole.ID,
	}); err != nil {
		t.Fatalf("grant the operator the admin role: %v", err)
	}

	client := iamv1connect.NewIamAdminServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, iamAdminBaseURL, connecthttp.WithReadMaxBytes(0))))
	if _, err := client.CreateGroup(connecttest.ClientRequest(connecttest.WithRequest(t, ctx, bearer(&iamv1.CreateGroupRequest{
		ProjectId: actorTypeOperatorE2EProjectID, Name: "team",
	}, tokens.AccessToken)))); err != nil {
		t.Fatalf("CreateGroup as the Operator: %v", err)
	}

	// Assert
	events := rec.all()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want 1: %+v", len(events), events)
	}
	if got := events[0]; got.ActorType != auditlog.ActorOperator || got.ActorID != operatorUserID || got.ProjectID != actorTypeOperatorE2EProjectID || got.Action != "iam.groups.create" {
		t.Errorf("event = %+v, want an operator-attributed iam.groups.create by %s on %s", got, operatorUserID, actorTypeOperatorE2EProjectID)
	}
}
