// Command iam-admin is IAM Admin's process entrypoint (design doc 2, 7):
// the low-frequency, write-centric management service. It serves the HTTP
// login/consent/token-hook surface hydralogin needs for the login
// flow, plus IamAdminService (User/ServiceAccount/Group/Role/RoleBinding
// CRUD) as a Connect handler (ADR-0014, Phase 9) - Connect transparently
// serves gRPC, gRPC-Web, and Connect protocol on the same endpoint, so this
// one handler covers CLI/SDK (gRPC) and Web Console (Connect/gRPC-Web)
// callers alike without a separate grpc-go server.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect/v2/connecthttp"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeycompat"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// last, after the drain and the audit flush.
const observabilityFlushTimeout = 5 * time.Second

// wrapHTTPHandler wraps mux (login/consent/logout/token-hook/device-*, plus
// the Connect adminServicePath handler already instrumented by
// observability.NewConnectOtelInterceptor above) in otelhttp so every request through it
// produces an HTTP server span on the process-global TracerProvider (design
// doc 4章 Phase 3). Not applied to platformMux: IamPlatformAdminService is
// Connect-only and already fully covered by its own otelconnect
// interceptor.
func wrapHTTPHandler(mux *http.ServeMux) http.Handler {
	return otelhttp.NewHandler(mux, "iam-admin")
}

func main() {
	logger := observability.NewLogger(os.Stdout)
	// SIGTERM (a rolling deploy, a node drain) and Ctrl-C end run gracefully:
	// in-flight requests drain, then the deferred cleanups run - the queued
	// audit events are flushed and the telemetry exporters are shut down.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Restore the default signal handling once the first signal arrives, so a
	// second Ctrl-C during a slow drain kills the process instead of being
	// swallowed.
	go func() {
		<-ctx.Done()
		stop()
	}()
	var err error
	switch {
	case len(os.Args) > 1 && os.Args[1] == rotateSecretKeyCommand:
		err = runRotateSecretKey(ctx, os.Stdout)
	case len(os.Args) > 1 && os.Args[1] == migrateCommand:
		err = runMigrate(ctx)
	default:
		err = run(ctx, logger)
	}
	stop()
	if err != nil {
		logger.Error("iam-admin: fatal", "error", err)
		os.Exit(1)
	}
}

// internalServiceAccountProjectID is the fixed "home Project" id
// IamPlatformAdminService's CreateInternalServiceAccount/
// ListInternalServiceAccounts RPC handlers use (ADR-0022 Decision 4,
// ADR-0025 Decision 1, ADR-0026) - retired from being a CLI flag's default
// here (`minerva-operator service-accounts create --name=<name>` now owns
// that operator-facing surface, ADR-0027) but still the fixed value those
// RPCs' idempotent find-or-create logic is scoped to
// (db/repo/service_account_repository.go's List), so it must stay exactly
// this constant, not a fresh uuid.NewString() per invocation. The nil UUID
// reads unambiguously as "no real project" to an operator inspecting the
// ServiceAccount row directly, while still being syntactically the uuid
// column requires.
const internalServiceAccountProjectID = "00000000-0000-0000-0000-000000000000"

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "iam-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "iam-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	valkeyRawClient, err := observability.NewValkeyClient(valkey.ClientOption{
		InitAddress:       []string{cfg.ValkeyAddr},
		Username:          cfg.ValkeyUsername,
		Password:          cfg.ValkeyPassword,
		PipelineMultiplex: cfg.ValkeyPipelineMultiplex,
	})
	if err != nil {
		return fmt.Errorf("connect valkey: %w", err)
	}
	defer valkeyRawClient.Close()
	valkeyClient := valkeycompat.NewAdapter(valkeyRawClient)
	effectivePermsCache := cache.NewEffectivePermissionsCache(valkeyClient)

	// Project lifecycle state from Project Service (ADR-0090): stored, then the
	// Project's L2 permissions are invalidated so authz re-masks on next miss.
	// Deferred after pool/valkey so it drains before they close.
	projectStates := admin.NewProjectStateService(repo.NewProjectStateRepository(pool), effectivePermsCache)
	stopProjectStates, err := startProjectStateSubscriber(ctx, cfg, projectStates.Apply)
	if err != nil {
		return err
	}
	defer stopProjectStates()
	if cfg.NATSURL == "" {
		logger.InfoContext(ctx, "iam-admin: project state subscription is off (IAM_ADMIN_NATS_URL is unset); deleting Projects keep their permissions")
	} else {
		logger.InfoContext(ctx, "iam-admin: subscribed to project state events", "nats", cfg.NATSURL)
	}

	// Enabled services from Project Service (ADR-0100): stored, then the
	// Project's L2 permissions are invalidated so authz re-masks on next miss.
	projectServices := admin.NewProjectServicesService(repo.NewProjectServiceEnablementRepository(pool), effectivePermsCache)
	stopProjectServices, err := startProjectServicesSubscriber(ctx, cfg, projectServices.Apply)
	if err != nil {
		return err
	}
	defer stopProjectServices()
	if cfg.NATSURL == "" {
		logger.InfoContext(ctx, "iam-admin: project services subscription is off (IAM_ADMIN_NATS_URL is unset); every OPT_IN service stays masked for every Project")
	} else {
		logger.InfoContext(ctx, "iam-admin: subscribed to project services events", "nats", cfg.NATSURL)
	}

	// authzClient answers requirePermission's CheckPermission calls
	// (docs/todo/iam-implementation-todo.md "IAM Admin自身のRPCに認可チェックが
	// 一つも存在しない"): dialed against the local Node Agent's UDS first,
	// falling back to IAM Authz directly if that socket is unreachable
	// (design doc 6.6), the same path every other IamAuthzServiceClient
	// caller is meant to use.
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	// Built after observability.Init (its metrics bind to that MeterProvider)
	// and deferred so the queue is flushed before observability shuts down.
	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	auditlog.AnnounceRecording(ctx, logger, "iam-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "IAM_ADMIN_AUDIT_WRITER_ADDR", "no IAM events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "iam-admin", shutdownAudit)

	// Same shape as the audit recorder above.
	notificationRecorder, shutdownNotifications, err := newNotificationRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	platformevents.AnnouncePublishing(ctx, logger, "iam-admin", cfg.NotificationWorkerAddr, cfg.NotificationSourceService, "IAM_ADMIN_NOTIFICATION_WORKER_ADDR", "no AccessRequest decision events are published")
	defer platformevents.ShutdownOnExit(ctx, logger, "iam-admin", shutdownNotifications)

	hydra := &hydralogin.HydraClient{AdminURL: cfg.HydraAdminURL}

	// Registering Web Console's Hydra client is idempotent (upsert by fixed
	// client_id, hydralogin.HydraClient.RegisterPublicClient), so doing it
	// on every boot needs no separate one-off seed job or manual runbook
	// step - only the env config below (design doc web-console-design.md 5).
	if cfg.WebConsoleClientID != "" {
		if err := hydra.RegisterPublicClient(ctx, cfg.WebConsoleClientID, "Web Console", cfg.WebConsoleRedirectURLs, cfg.WebConsolePostLogoutRedirectURLs); err != nil {
			return fmt.Errorf("register web console public client: %w", err)
		}
	}

	// Operator Console (ADR-0017/ADR-0022) registers the same way, opt-in via
	// its own client_id - it is a separate SPA from Web Console (different
	// origin/redirect_uris), talking to IamPlatformAdminService's internal
	// entrypoint rather than IamAdminService's public one.
	if cfg.OperatorConsoleClientID != "" {
		if err := hydra.RegisterPublicClient(ctx, cfg.OperatorConsoleClientID, "Operator Console", cfg.OperatorConsoleRedirectURLs, cfg.OperatorConsolePostLogoutRedirectURLs); err != nil {
			return fmt.Errorf("register operator console public client: %w", err)
		}
	}

	// The CLIs' client is upserted the same way, opt-in via CLIClientID. It
	// signs Users in over Hydra's device authorization grant (ADR-0166).
	if cfg.CLIClientID != "" {
		if err := hydra.RegisterCLIClient(ctx, cfg.CLIClientID); err != nil {
			return fmt.Errorf("register cli client: %w", err)
		}
	}

	// Login identity providers (ADR-0120): master keys, the config seed, and the
	// DB-backed registry. All of it is validated here so a bad secret reference or
	// issuer stops the process instead of breaking a login button later.
	secretResolver := secretref.NewResolver()
	secretKeys, err := secretbox.LoadKeyring(ctx, secretResolver, cfg.SecretEncryptionKeys)
	if err != nil {
		return fmt.Errorf("load secret encryption keys: %w", err)
	}
	identityProviderRepo := repo.NewIdentityProviderRepository(pool)
	configProviders, err := hydralogin.ParseConfigProviders(cfg.LoginProvidersJSON, cfg.LoginAllowInsecureIdP)
	if err != nil {
		return err
	}
	if err := hydralogin.SeedConfigProviders(ctx, identityProviderRepo, configProviders); err != nil {
		return err
	}
	providerRegistry := &hydralogin.DBProviderRegistry{
		Store: identityProviderRepo, Secrets: secretResolver, Keys: secretKeys,
		RedirectURL: cfg.LoginRedirectURL, AllowInsecure: cfg.LoginAllowInsecureIdP, Logger: logger,
	}
	if err := providerRegistry.Validate(ctx); err != nil {
		return fmt.Errorf("validate login providers: %w", err)
	}
	secureCookies := strings.HasPrefix(cfg.LoginRedirectURL, "https://")
	loginState := hydralogin.LoginStateCodec{Keys: secretKeys, Secure: secureCookies}

	userRepo := repo.NewUserRepository(pool)
	// Logins are platform-scope events (audit-log-design.md 1.1節), recorded
	// through the same queue as every other IAM event; with the audit writer
	// unset auditRecorder discards them.
	loginAudit, err := hydralogin.NewLoginAudit(auditRecorder, internalServiceAccountProjectID, hydralogin.LoginAuditOptions{})
	if err != nil {
		return fmt.Errorf("login audit: %w", err)
	}
	serviceAccountRepo := repo.NewServiceAccountRepository(pool)
	groupRepo := repo.NewGroupRepository(pool)
	roleRepo := repo.NewRoleRepository(pool)
	roleBindingRepo := repo.NewRoleBindingRepository(pool)
	permissionRepo := repo.NewPermissionRepository(pool)
	platformOperatorRepo := repo.NewPlatformOperatorRepository(pool)
	accessRequestRepo := repo.NewProjectAccessRequestRepository(pool)
	trustedSystemServiceRepo := repo.NewTrustedSystemServiceRepository(pool)
	workloadIdentityBindingRepo := repo.NewWorkloadIdentityBindingRepository(pool)

	roleBindingService := admin.NewRoleBindingService(roleBindingRepo, effectivePermsCache)
	// serviceGroupService keeps each trusted ServiceAccount in its service's group
	// in the internal Project (ADR-0098). It adds members through
	// GroupMembershipService so a membership change invalidates the L2 cache of
	// every Project whose RoleBindings name the group.
	serviceGroupService := admin.NewServiceGroupService(groupRepo, admin.NewGroupMembershipService(groupRepo, effectivePermsCache), internalServiceAccountProjectID)
	// catalogService is shared by platformServer's RPCs below and by
	// hydralogin.CallbackHandler's ProjectAdmins collaborator further down
	// (admin.NewInternalProjectAdminService) - both resolve the
	// migration-seeded "strategos" basic role by name via GetRoleByName.
	catalogService := admin.NewCatalogService(permissionRepo, roleRepo, admin.WithCacheInvalidation(effectivePermsCache))

	// The issuer registry is shared by the WorkloadIdentityBinding RPCs (which
	// register Hydra trust from a cluster's keys), the trust sync and the token
	// exchange handler mounted further down.
	issuerRegistry, err := newIssuerRegistry(ctx, cfg)
	if err != nil {
		return fmt.Errorf("workload identity issuer registry: %w", err)
	}
	// serviceAccountOptions make deleting a ServiceAccount also revoke its
	// WorkloadIdentityBindings' Hydra grants and invalidate its project's L2
	// cache. Every ServiceAccountService below takes them, and
	// serviceAccountService is shared with projectDeletionService, so deleting
	// a project's ServiceAccounts removes their Hydra state the same way
	// DeleteServiceAccount does.
	serviceAccountOptions := []admin.ServiceAccountOption{admin.WithProjectCacheInvalidation(effectivePermsCache)}
	if revoker := newBindingRevoker(cfg, workloadIdentityBindingRepo, &http.Client{Timeout: workloadIdentityHTTPTimeout}, issuerRegistry); revoker != nil {
		serviceAccountOptions = append(serviceAccountOptions, admin.WithBindingRevoker(revoker))
	}
	serviceAccountService := admin.NewServiceAccountService(serviceAccountRepo, hydra, serviceAccountOptions...)
	go runProvisioningReaper(ctx, logger, serviceAccountService, provisioningSweepInterval)
	mcpClientRepo := repo.NewMCPClientRepository(pool)
	mcpClientService := admin.NewMCPClientService(mcpClientRepo, hydra)
	adminOptions := []admin.ServerOption{
		admin.WithAuditRecorder(auditRecorder),
		admin.WithNotificationRecorder(notificationRecorder),
		admin.WithLogger(logger),
		admin.WithTrustedServiceAccounts(trustedSystemServiceRepo),
		admin.WithServiceGroups(groupRepo, internalServiceAccountProjectID),
		admin.WithRoleBindingValidation(groupRepo),
		admin.WithMCPClients(mcpClientService),
	}

	// Organization Service is opt-in via OrganizationPlatformAdminAddr
	// (mirrors CLIClientID/HydraClientID's "empty disables" shape) - dialed
	// lazily here, not at package init, since it needs ctx for its token
	// source. One client serves both the login-time platform-Organization
	// membership grant below and ListUsers' Organization scoping; without it
	// ListUsers stays Unimplemented rather than listing every user.
	var organizationPlatformAdminClient organizationv1.OrganizationPlatformAdminServiceClient
	if cfg.OrganizationPlatformAdminAddr != "" {
		organizationPlatformAdminClient, err = dialOrganizationPlatformAdmin(ctx, cfg)
		if err != nil {
			return err
		}
		adminOptions = append(adminOptions, admin.WithOrganizationMembers(admin.NewOrganizationMemberDirectory(organizationPlatformAdminClient)))
	} else {
		logger.InfoContext(ctx, "iam-admin: ListUsers is off (IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR is unset; it needs Organization Service to scope users to an Organization)")
	}
	bindingOption, err := newWorkloadIdentityBindingOption(ctx, cfg, workloadIdentityBindingRepo, &http.Client{Timeout: workloadIdentityHTTPTimeout}, issuerRegistry)
	if err != nil {
		return err
	}
	if bindingOption != nil {
		adminOptions = append(adminOptions, bindingOption)
	} else {
		logger.InfoContext(ctx, "iam-admin: WorkloadIdentityBinding RPCs are off (IAM_ADMIN_APPLICATION_PLATFORM_ADDR is unset)")
	}

	if startWorkloadIdentityTrustSync(ctx, cfg, workloadIdentityBindingRepo, &http.Client{Timeout: workloadIdentityHTTPTimeout}, issuerRegistry) {
		logger.InfoContext(ctx, "iam-admin: workload identity trust sync is on", "interval", cfg.WorkloadIdentity.TrustSyncInterval)
	}

	adminServer := admin.NewServer(
		admin.NewUserService(userRepo),
		serviceAccountService,
		admin.NewGroupService(groupRepo, effectivePermsCache),
		admin.NewGroupMembershipService(groupRepo, effectivePermsCache),
		admin.NewCustomRoleService(roleRepo, permissionRepo, effectivePermsCache),
		roleBindingService,
		permissionRepo,
		// Approve internally calls roleBindingService.Create (design doc
		// 10.5), so both RPC surfaces share the same L2-cache-invalidating
		// instance rather than each writing to role_bindings independently.
		admin.NewAccessRequestService(accessRequestRepo, roleBindingService),
		authzClient,
		adminOptions...,
	)
	adminInterceptorOpt, err := observability.NewConnectOtelInterceptor("iam-admin")
	if err != nil {
		return err
	}
	adminServiceServer := connect.NewServer(adminInterceptorOpt)
	iamv1connect.RegisterIamAdminServiceHandler(adminServiceServer, adminServer)

	// platformServer implements IamPlatformAdminService (ADR-0022): the
	// catalog-registration RPCs (RegisterPermission/RegisterPredefinedRole,
	// moved off IamAdminService above) plus the four bootstrap operations
	// this file's CLI flags used to run directly before being retired in
	// favor of `minerva-operator bootstrap ...` (ADR-0027) - the flags are
	// gone, but the RPC handlers below still share the same
	// catalog/accounts collaborators those flags used to call directly (no
	// logic duplication), unlike adminServer, takes no authzClient at all -
	// this surface's only protection is that cfg.PlatformHTTPAddr's
	// listener below must never be reachable from the public Traefik
	// entrypoint HTTPAddr is exposed through.
	platformOptions := []admin.PlatformServerOption{
		// The same recorder adminServer above uses, so both surfaces' events go
		// through one queue to one audit-writer connection.
		admin.WithPlatformAuditRecorder(auditRecorder),
		// Operator Console's all-users search (ListAllUsers); the tenant-facing
		// ListUsers is scoped to one Organization instead.
		admin.WithPlatformUsers(admin.NewUserService(userRepo)),
		admin.WithPlatformRevokedMCPClients(mcpClientRepo),
		admin.WithPlatformAppliedServices(repo.NewProjectServiceEnablementRepository(pool)),
		// DeactivateUser/ReactivateUser (ADR-0139): the flag, and the revocation
		// of the user's Hydra sessions and refresh tokens.
		admin.WithPlatformUserDeactivation(userRepo, hydra),
		// Same notificationRecorder instance adminServer above uses (line
		// ~271), so CreateAccessRequest/GrantOperator/RevokeOperator's events
		// (notification_events.go) go through the same queue.
		admin.WithPlatformNotificationRecorder(notificationRecorder),
		// Login IdP management (ADR-0120). Invalidate makes a change effective on
		// this replica at once; other replicas pick it up within the registry's
		// cache TTL.
		admin.WithPlatformIdentityProviders(
			admin.NewIdentityProviderService(identityProviderRepo, secretKeys, providerRegistry.Invalidate).
				WithInsecureIdPURLs(cfg.LoginAllowInsecureIdP)),
		admin.WithPlatformLogger(logger),
	}
	projectAgentOption, err := newProjectAgentOption(ctx, cfg, issuerRegistry)
	if err != nil {
		return fmt.Errorf("project agent resolver: %w", err)
	}
	if projectAgentOption != nil {
		platformOptions = append(platformOptions, projectAgentOption)
	}
	if clusterTrustOption := newClusterTrustOption(issuerRegistry); clusterTrustOption != nil {
		platformOptions = append(platformOptions, clusterTrustOption)
	}
	// Excluding an Organization member removes their access from the
	// Organization's Projects (ADR-0139). It needs Project Service's platform
	// listener, the same address workload identity uses; without it the RPC is
	// Unimplemented and Organization Service's RemoveMember fails closed.
	if cfg.WorkloadIdentity.Enabled() {
		projects, err := dialProjectPlatform(ctx, cfg)
		if err != nil {
			return fmt.Errorf("organization access removal: %w", err)
		}
		platformOptions = append(platformOptions, admin.WithPlatformOrganizationAccessRemoval(
			admin.NewOrganizationAccessRemovalService(admin.NewProjectOrganizationDirectory(projects), roleBindingRepo, effectivePermsCache)))
	}
	platformServer := admin.NewPlatformServer(
		catalogService,
		permissionRepo,
		admin.NewServiceAccountService(serviceAccountRepo, hydra, serviceAccountOptions...),
		func(endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
			return dialServiceOperator(ctx, cfg, endpoint)
		},
		internalServiceAccountProjectID,
		// Same *AccessRequestService instance adminServer above uses - both
		// surfaces share Approve's role_bindings write path, and here Create/
		// Withdraw/ListForOperators are the Operator Console-only RPCs
		// ADR-0023 moved off IamAdminService.
		admin.NewAccessRequestService(accessRequestRepo, roleBindingService),
		admin.NewPlatformOperatorService(platformOperatorRepo, admin.NewUserService(userRepo)),
		// Trusted system service registry + GrantProjectAdminRole/
		// GrantRoleToServiceGroup (ADR-0025, ADR-0098): roleBindingService is the
		// same L2-cache-invalidating instance adminServer's CreateRoleBinding and
		// Approve above already share, so those grants write through that one
		// path too rather than a second, uninvalidated one. Registering a
		// ServiceAccount with a service_group also puts it in that group.
		admin.NewTrustedSystemServiceService(trustedSystemServiceRepo, admin.NewServiceAccountService(serviceAccountRepo, hydra, serviceAccountOptions...), hydra, admin.WithServiceGroupMembership(serviceGroupService)),
		roleBindingService,
		serviceGroupService,
		platformOptions...,
	)
	platformInterceptorOpt, err := observability.NewConnectOtelInterceptor("iam-admin", otelconnect.WithTrustRemote())
	if err != nil {
		return err
	}
	// Both internal handlers trust ForwardAuth's status headers, so a pod that reaches the
	// listener directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "IAM_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	// The binding policy narrows which trusted services reach each RPC
	// (ADR-0125); the handler's own guard still runs after it.
	platformServiceServer := connect.NewServer(platformInterceptorOpt, reverify, caller.ServiceBindingInterceptor(admin.PlatformServiceBindingPolicy()))
	iamv1connect.RegisterIamPlatformAdminServiceHandler(platformServiceServer, platformServer)

	// IAM's own ServiceOperatorService (ADR-0075): registered like any other
	// service (operator_endpoint host "iam-operator.traefik.svc.cluster.local"), it lets the
	// Project deletion cascade call OnProjectDeleted as the last stage. It
	// shares this internal-only listener with IamPlatformAdminService - both
	// are guarded by platform status claims alone and must stay off the public
	// Traefik entrypoint.
	projectDeletionService := admin.NewProjectDeletionService(serviceAccountService, repo.NewProjectDataRepository(pool), effectivePermsCache)
	serviceOperatorServer := connect.NewServer(platformInterceptorOpt, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(serviceOperatorServer, admin.NewServiceOperatorServer(projectDeletionService))
	platformMux := observability.NewConnectInternalMux(platformServiceServer, serviceOperatorServer)
	platformHTTPServer := httpserve.NewServer(platformMux)
	platformListener, err := net.Listen("tcp4", cfg.PlatformHTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.PlatformHTTPAddr, err)
	}
	logger.InfoContext(ctx, "iam-admin: IamPlatformAdminService HTTP listening (ADR-0022: must stay off the public Traefik entrypoint)", "addr", cfg.PlatformHTTPAddr)

	// OrganizationMembers is opt-in via OrganizationPlatformAdminAddr (dialed
	// above, shared with ListUsers' Organization scoping).
	var organizationMembers hydralogin.OrganizationMembershipGranter
	if organizationPlatformAdminClient != nil {
		organizationMembers = admin.NewPlatformOrganizationMembershipService(organizationPlatformAdminClient)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /iam/login", &hydralogin.LoginHandler{Hydra: hydra, Providers: providerRegistry, State: loginState})
	mux.Handle("GET /iam/login/providers", &hydralogin.ProvidersHandler{Providers: providerRegistry})
	mux.Handle("GET /iam/login/callback", &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: providerRegistry, State: loginState, Users: userRepo, UserStatus: userRepo,
		Operators: platformOperatorRepo,
		// ProjectAdmins makes IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL's user
		// admin of the internal Project too (ADR-0025 Decision 1), sharing
		// catalogService/roleBindingService with platformServer above.
		ProjectAdmins: admin.NewInternalProjectAdminService(catalogService, roleBindingService, internalServiceAccountProjectID),
		// OrganizationMembers makes that same user owner of the platform
		// Organization (ADR-0058's 2026-09-25 追記 2件目) - nil (disabled)
		// unless OrganizationPlatformAdminAddr is configured.
		OrganizationMembers:       organizationMembers,
		BootstrapOperatorEmail:    cfg.BootstrapOperatorEmail,
		BootstrapOperatorProvider: cfg.BootstrapOperatorProvider,
		Logger:                    logger,
		Audit:                     loginAudit,
	})
	go runMCPClientReaper(ctx, logger, mcpClientService, mcpClientSweepInterval)
	consentHandler := &hydralogin.ConsentHandler{
		Hydra:      hydra,
		MCPClients: mcpClientRepo,
		Accounts:   userRepo,
		Secure:     secureCookies,
		// Only these are granted without asking, outside a device flow; unset
		// ids match nothing.
		FirstPartyClients: []string{cfg.WebConsoleClientID, cfg.OperatorConsoleClientID, cfg.CLIClientID},
	}
	mux.Handle("GET /iam/consent", consentHandler)
	mux.Handle("POST /iam/consent", consentHandler)
	// RFC 7591 registration for MCP clients (ADR-0165). Public: it needs no
	// credentials, and what it accepts is bounded by RegisterHandler.
	mux.Handle("POST /iam/register", &hydralogin.RegisterHandler{Clients: hydra, Records: mcpClientRepo, AllowedRedirectHosts: cfg.MCPRegistrationRedirectHosts})
	mux.Handle("GET /iam/logout", &hydralogin.LogoutHandler{Hydra: hydra})
	mux.Handle("POST /iam/token-hook", &hydralogin.TokenHookHandler{
		Accounts: serviceAccountRepo, Operators: platformOperatorRepo, TrustedServices: trustedSystemServiceRepo, Users: userRepo,
		WorkloadBindings: workloadIdentityBindingRepo,
		MCPClients:       mcpClientRepo,
	})
	connecthttp.Mount(mux, adminServiceServer)
	// Served without a Bearer token by design (see newWorkloadIdentityServer);
	// only registered when IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR is set.
	if server := newWorkloadIdentityServer(cfg, workloadIdentityBindingRepo, &http.Client{Timeout: workloadIdentityHTTPTimeout}, issuerRegistry, auditRecorder); server != nil {
		connecthttp.Mount(mux, server, connecthttp.WithReadMaxBytes(workloadIdentityMaxRequestBytes))
	}
	mux.Handle("/metrics", observability.MetricsHandler())

	// The pages of Hydra's device authorization grant (ADR-0166). Agents'
	// MCP clients use them too, so they do not depend on CLIClientID.
	mux.Handle("/iam/device/verify", &hydralogin.DeviceVerifyHandler{Hydra: hydra, Secure: secureCookies})
	mux.Handle("GET /iam/device/done", hydralogin.DeviceDoneHandler{})
	if cfg.CLIClientID != "" {
		mux.Handle("GET /iam/device/config", &hydralogin.DeviceConfigHandler{
			ClientID:         cfg.CLIClientID,
			HydraPublicURL:   hydraBrowserURL(cfg),
			Endpoint:         cfg.GatewayEndpoint,
			OperatorEndpoint: cfg.OperatorGatewayEndpoint,
		})
	}

	// Cleartext HTTP/2 (h2c) is required for the Connect handler above to
	// actually be reachable by a real gRPC client (the CLI/SDK,
	// grpc.NewClient + insecure.NewCredentials()): plain HTTP/1.1 - what a
	// bare http.ListenAndServe serves - cannot carry gRPC's framing at all,
	// contrary to this file's own historical assumption that Connect's
	// protocol multiplexing alone was sufficient (verified empirically in
	// grpc_transport_test.go: a real gRPC call fails without h2c and succeeds
	// with it). TLS termination (Traefik, ADR-0002) would also satisfy gRPC's
	// HTTP/2 requirement in production, but h2c additionally keeps this
	// reachable for loopback/test use without TLS. httpserve.NewServer enables
	// it through http.Server.Protocols rather than h2c.NewHandler, so Shutdown
	// can still drain the HTTP/2 connections.
	httpServer := httpserve.NewServer(wrapHTTPHandler(mux))

	// "tcp4" (not "tcp" + ListenAndServe's default wildcard-favors-IPv6
	// dual-stack socket) so the listener has a genuine IPv4 entry in
	// /proc/net/tcp: WSL2's localhost-forwarding only relays a port to
	// Windows for the address families it sees there, and a dual-stack
	// socket shows up solely under /proc/net/tcp6 - Docker Desktop's
	// host.docker.internal (an IPv4 address, used by Hydra's token hook
	// - deploy/dev/compose/hydra/hydra.yml) then has no IPv4 relay to connect through
	// and gets a bare "connection refused", even though every IPv6 path
	// (including plain curl from the WSL host itself) works fine.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		_ = platformListener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	logger.InfoContext(ctx, "iam-admin: HTTP listening", "addr", cfg.HTTPAddr)

	// Runs until ctx is cancelled (SIGTERM) or either listener fails, then
	// drains both; the deferred audit flush and observability shutdown run
	// only after that returns.
	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: platformHTTPServer, Listener: platformListener},
	)
}
