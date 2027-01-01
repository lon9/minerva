package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/svcauth"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

// workloadIdentityHTTPTimeout bounds the JWKS fetch and the Hydra token
// request made while a caller waits on the (unauthenticated) exchange RPC.
const workloadIdentityHTTPTimeout = 10 * time.Second

// workloadIdentityMaxRequestBytes bounds the unauthenticated request body; a
// projected token is 1-2 KiB.
const workloadIdentityMaxRequestBytes = 16 << 10

// workloadIdentityBindings is *repo.WorkloadIdentityBindingRepository's
// method set, which workloadidentity.PostgresStore requires.
type workloadIdentityBindings interface {
	Create(ctx context.Context, serviceAccountID, issuer, subject, audience string) (repo.WorkloadIdentityBinding, error)
	GetByID(ctx context.Context, id string) (repo.WorkloadIdentityBinding, error)
	GetByIssuerSubject(ctx context.Context, issuer, subject string) (repo.WorkloadIdentityBinding, error)
	ListByServiceAccount(ctx context.Context, serviceAccountID string) ([]repo.WorkloadIdentityBinding, error)
	ListByProject(ctx context.Context, projectID string) ([]repo.WorkloadIdentityBinding, error)
	ListByIssuer(ctx context.Context, issuer string) ([]repo.WorkloadIdentityBinding, error)
	SetHydraGrantID(ctx context.Context, id, grantID string) error
	Delete(ctx context.Context, id string) error
}

// newIssuerRegistry builds the registry of workload cluster issuers (ADR-0097),
// read from Project Service's cluster list, or returns (nil, nil) when workload
// identity is not configured. One registry is shared by the token exchange
// handler, the binding RPCs and the trust sync so they see the same clusters.
// The cluster JWKS are public OIDC discovery documents, so they are fetched
// without credentials (clusterJWKSClient).
func newIssuerRegistry(ctx context.Context, cfg config) (*workloadidentity.IssuerRegistry, error) {
	if !cfg.WorkloadIdentity.Enabled() {
		return nil, nil
	}
	jwks, err := clusterJWKSClient(cfg.WorkloadIdentity.ClusterCAFile)
	if err != nil {
		return nil, err
	}
	jwks.Watch(ctx, platformtls.DefaultReloadInterval, slog.Default())
	projects, err := dialProjectPlatform(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var opts []workloadidentity.IssuerRegistryOption
	if cfg.WorkloadIdentity.ClusterJWKSAllowHTTP {
		opts = append(opts, workloadidentity.AllowInsecureJWKS())
	}
	return workloadidentity.NewIssuerRegistry(workloadidentity.NewProjectClusterIssuers(projects), jwks.Client(), opts...), nil
}

// clusterJWKSClient fetches the workload clusters' JWKS. A kube-apiserver's certificate comes from
// its cluster's own CA, so caFile (a PEM bundle of those CAs) is added to the system roots; empty
// leaves only the system roots.
//
// The file is read again while iam-admin runs, so the CA of a cluster added by `join` is trusted
// without a restart. A bundle that no longer parses is refused and the trust in use is kept.
func clusterJWKSClient(caFile string) (*platformtls.ReloadingClient, error) {
	client, err := platformtls.NewReloadingHTTPClient(caFile, workloadIdentityHTTPTimeout)
	if err != nil {
		return nil, fmt.Errorf("IAM_ADMIN_CLUSTER_CA_FILE: %w", err)
	}
	return client, nil
}

// dialProjectPlatform dials ProjectPlatformAdminService (project-admin's
// internal-only listener) as IAM Admin's own trusted ServiceAccount.
func dialProjectPlatform(ctx context.Context, cfg config) (projectv1.ProjectPlatformAdminServiceClient, error) {
	addr := cfg.WorkloadIdentity.ProjectPlatformAddr
	projects, err := svcauth.DialClient(ctx, addr, iamHydraTokenURL(cfg), cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		projectv1.NewProjectPlatformAdminServiceClient)
	if err != nil {
		return nil, fmt.Errorf("dial project platform %s: %w", addr, err)
	}
	return projects, nil
}

// newProjectAgentOption enables IamPlatformAdminService.ResolveProjectAgent
// (ADR-0132), or returns (nil, nil) when workload identity or the pull audience
// is not configured. Pod tokens are verified against the cluster named by their
// iss with the pull audience, and the Namespace's Project and cluster come from
// Project Service.
func newProjectAgentOption(ctx context.Context, cfg config, registry *workloadidentity.IssuerRegistry) (admin.PlatformServerOption, error) {
	wi := cfg.WorkloadIdentity
	if !wi.Enabled() || wi.PullAudience == "" {
		return nil, nil
	}
	projects, err := dialProjectPlatform(ctx, cfg)
	if err != nil {
		return nil, err
	}
	resolver := workloadidentity.NewProjectAgentResolver(
		workloadidentity.NewMultiIssuerVerifier(registry, wi.PullAudience),
		registry,
		workloadidentity.NewProjectEnvironmentLookup(projects),
	)
	return admin.WithPlatformProjectAgents(resolver), nil
}

// newClusterTrustOption enables IamPlatformAdminService.CheckClusterTokenTrust
// (ADR-0147), or returns nil when workload identity is not configured.
func newClusterTrustOption(registry *workloadidentity.IssuerRegistry) admin.PlatformServerOption {
	if registry == nil {
		return nil
	}
	return admin.WithPlatformClusterTrust(workloadidentity.NewClusterTrustChecker(registry))
}

// newWorkloadIdentityServer builds the server of IamWorkloadIdentityService, or
// returns nil when workload identity is not configured.
//
// The returned server must be mounted on the public mux only, with
// workloadIdentityMaxRequestBytes as its read limit: callers hold no
// Bearer token yet (this RPC is how they get one), so it deliberately has no
// authentication interceptor - the projected ServiceAccountToken in the body
// is verified by workloadidentity.ExchangeService instead. It must never be
// added to platformMux, and its Traefik route must not use the ForwardAuth chain.
//
// httpClient talks to Hydra. Tokens are verified against the JWKS of the
// cluster named by their iss, which must be a registered cluster's issuer.
func newWorkloadIdentityServer(cfg config, bindings workloadIdentityBindings, httpClient *http.Client, registry *workloadidentity.IssuerRegistry, audit auditlog.Recorder) *connect.Server {
	wi := cfg.WorkloadIdentity
	if !wi.Enabled() {
		return nil
	}
	verifier := workloadidentity.NewMultiIssuerVerifier(registry, wi.Audience)
	exchanger := workloadidentity.NewHydraExchanger(httpClient, cfg.HydraPublicURL, wi.ClientID, wi.ClientSecret, svcauth.GatewayAudience)
	exchange := workloadidentity.NewExchangeService(verifier, workloadidentity.NewPostgresStore(bindings), exchanger,
		workloadidentity.WithExchangeAudit(audit, internalServiceAccountProjectID))
	server := connect.NewServer()
	iamv1connect.RegisterIamWorkloadIdentityServiceHandler(server, workloadidentity.NewConnectServer(exchange))
	return server
}

// newWorkloadIdentityBindingOption enables the WorkloadIdentityBinding RPCs on
// IamAdminService, or returns (nil, nil) when ApplicationPlatformAddr is unset
// so they stay Unimplemented. Creating a binding registers Hydra trust for the
// workload's subject under its cluster's issuer (httpClient, using the Hydra
// Admin API) and asks Application Service whether the Application is the
// caller's Project's, and which cluster it runs on, authenticated as IAM
// Admin's own trusted ServiceAccount.
func newWorkloadIdentityBindingOption(ctx context.Context, cfg config, bindings workloadIdentityBindings, httpClient *http.Client, registry *workloadidentity.IssuerRegistry) (admin.ServerOption, error) {
	if cfg.ApplicationPlatformAddr == "" {
		return nil, nil
	}
	wi := cfg.WorkloadIdentity
	applications, err := svcauth.DialClient(ctx, cfg.ApplicationPlatformAddr, iamHydraTokenURL(cfg), cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		applicationv1.NewApplicationPlatformServiceClient)
	if err != nil {
		return nil, fmt.Errorf("dial application platform %s: %w", cfg.ApplicationPlatformAddr, err)
	}
	var functionOwners *admin.FunctionOwnershipClient
	if cfg.FunctionPlatformAddr != "" {
		functions, err := svcauth.DialClient(ctx, cfg.FunctionPlatformAddr, iamHydraTokenURL(cfg), cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			functionv1.NewFunctionPlatformServiceClient)
		if err != nil {
			return nil, fmt.Errorf("dial function platform %s: %w", cfg.FunctionPlatformAddr, err)
		}
		functionOwners = admin.NewFunctionOwnershipClient(functions)
	}
	trust := workloadidentity.NewHydraTrust(httpClient, cfg.HydraAdminURL, registry)
	service := workloadidentity.NewBindingService(workloadidentity.NewPostgresStore(bindings), trust, registry, wi.Audience)
	if functionOwners == nil {
		// A nil *FunctionOwnershipClient inside the interface would not be nil.
		return admin.WithWorkloadIdentityBindings(service, admin.NewApplicationOwnershipClient(applications), nil), nil
	}
	return admin.WithWorkloadIdentityBindings(service, admin.NewApplicationOwnershipClient(applications), functionOwners), nil
}

// newBindingRevoker returns the BindingService that ServiceAccount deletion
// uses to revoke the account's Hydra JWT Bearer grants, or nil when workload
// identity is not configured (no binding can exist then). It does not depend on
// ApplicationPlatformAddr, which only gates the binding RPCs.
func newBindingRevoker(cfg config, bindings workloadIdentityBindings, httpClient *http.Client, registry *workloadidentity.IssuerRegistry) *workloadidentity.BindingService {
	wi := cfg.WorkloadIdentity
	if !wi.Enabled() {
		return nil
	}
	trust := workloadidentity.NewHydraTrust(httpClient, cfg.HydraAdminURL, registry)
	return workloadidentity.NewBindingService(workloadidentity.NewPostgresStore(bindings), trust, registry, wi.Audience)
}

// startWorkloadIdentityTrustSync launches the job that keeps Hydra's JWT Bearer
// grants matching every workload cluster issuer's current signing keys, and
// reports whether it started (false when workload identity is not configured).
// It stops with ctx.
func startWorkloadIdentityTrustSync(ctx context.Context, cfg config, bindings workloadIdentityBindings, httpClient *http.Client, registry *workloadidentity.IssuerRegistry) bool {
	wi := cfg.WorkloadIdentity
	if !wi.Enabled() {
		return false
	}
	trust := workloadidentity.NewHydraTrust(httpClient, cfg.HydraAdminURL, registry)
	sync := workloadidentity.NewMultiIssuerTrustSynchronizer(workloadidentity.NewPostgresStore(bindings), trust, registry)
	go sync.Run(ctx, wi.TrustSyncInterval)
	return true
}
