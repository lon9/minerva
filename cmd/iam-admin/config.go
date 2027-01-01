package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/platformevents"
)

// defaultDatabaseMaxConns replaces pgxpool's own library default
// (max(4, GOMAXPROCS)), which scales with the host's CPU count rather than
// this service's actual concurrency needs (2026-09-09 resource-minimization
// architecture decision). IAM Admin is deliberately the low-frequency,
// write-heavy management surface (ADR-0005), so it defaults smaller than
// IAM Authz's (cmd/iam-authz/config.go).
//
// defaultValkeyPipelineMultiplex is valkey-go's ClientOption.PipelineMultiplex
// (ADR-0032): unlike go-redis's PoolSize (N independent pooled connections,
// each serving one in-flight command at a time), valkey-go already
// multiplexes many concurrent commands over a single TCP connection via
// pipelining, so 0 (2^0 = 1 connection) is enough for this service's
// current concurrency needs without the same "scale it up for a
// low-frequency surface" tuning go-redis's PoolSize needed.
const (
	defaultDatabaseMaxConns        = 5
	defaultValkeyPipelineMultiplex = 0
)

const defaultNATSReplicas = 1

// config holds cmd/iam-admin's env-derived wiring: Postgres, Hydra Admin
// API, and the login identity provider wiring (design doc 3, 7, ADR-0120). There is no existing env-config convention elsewhere in this
// repo (mirrors cmd/iam-authz/config.go's shape).
type config struct {
	DatabaseURL string
	HTTPAddr    string
	// PlatformHTTPAddr is IamPlatformAdminService's own listener (ADR-0022):
	// a second, independent http.Server in this same process, serving
	// catalog-registration/bootstrap RPCs with no CheckPermission guard at
	// all. Its protection is purely that this listener must never be
	// reachable from the public Traefik entrypoint HTTPAddr is exposed
	// through - only from an internal-only network boundary (ADR-0022
	// Decision 3). Defaults to a distinct port from HTTPAddr so the two
	// never collide when both are left at their defaults.
	PlatformHTTPAddr string
	ValkeyAddr       string
	// ValkeyUsername and ValkeyPassword name this service\'s ACL user on a shared
	// Valkey (ADR-0158). Both empty connects without authentication.
	ValkeyUsername string
	ValkeyPassword string
	// DatabaseMaxConns/ValkeyPipelineMultiplex bound pgxpool's connection
	// pool/valkey-go's connection multiplexing (see defaultDatabaseMaxConns's
	// doc comment for why these are explicit rather than left at each
	// library's own default).
	DatabaseMaxConns        int32
	ValkeyPipelineMultiplex int

	HydraAdminURL string

	// LoginRedirectURL is IAM Admin's login callback URL
	// (<public base>/iam/login/callback), the redirect URI registered with
	// every login identity provider (ADR-0120).
	LoginRedirectURL string
	// LoginProvidersJSON is IAM_ADMIN_LOGIN_PROVIDERS: a JSON array seeded
	// into identity_providers on boot (hydralogin.ParseConfigProviders).
	// Client secrets appear only as references (env:NAME, file:/path). May be
	// empty when every provider is registered through the Operator API.
	LoginProvidersJSON string
	// SecretEncryptionKeys is IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF:
	// "<key_id>=<secret ref>[,<key_id>=<secret ref>...]", the first entry
	// being the active master key (pkg/secretbox.LoadKeyring). It protects
	// Operator-registered client secrets and the login-state cookie.
	SecretEncryptionKeys string
	// LoginAllowInsecureIdP permits http / private-address identity
	// providers. Development and e2e mocks only.
	LoginAllowInsecureIdP bool

	// BootstrapOperatorEmail is the instance's initial Platform Operator
	// email (design doc 10.4). Empty disables bootstrap registration -
	// there is no requirement that every deployment have one wired up this
	// way, so this is intentionally not in the required-vars list below.
	BootstrapOperatorEmail string
	// BootstrapOperatorProvider pins the bootstrap match to one login provider
	// id (IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER); required whenever
	// BootstrapOperatorEmail is set.
	BootstrapOperatorProvider string

	// WebConsoleClientID/WebConsoleRedirectURLs/
	// WebConsolePostLogoutRedirectURLs register Web Console as Hydra's
	// public OAuth2 client on every boot (web-console-design.md 5章). Empty
	// WebConsoleClientID disables registration - mirrors
	// BootstrapOperatorEmail's "empty disables" shape, since not every
	// deployment boots iam-admin with Hydra already reachable (e.g. a
	// unit-test-only build), so this is intentionally not required either.
	WebConsoleClientID               string
	WebConsoleRedirectURLs           []string
	WebConsolePostLogoutRedirectURLs []string

	// OperatorConsoleClientID/OperatorConsoleRedirectURLs/
	// OperatorConsolePostLogoutRedirectURLs register Operator Console
	// (ADR-0017/ADR-0022) as Hydra's public OAuth2 client, mirroring
	// WebConsoleClientID's "empty disables" shape above - Operator Console
	// is a separate SPA (different origin/redirect_uris) from Web Console,
	// so it needs its own client registration.
	OperatorConsoleClientID               string
	OperatorConsoleRedirectURLs           []string
	OperatorConsolePostLogoutRedirectURLs []string

	// MCPRegistrationRedirectHosts are the hosts an https redirect URI may use
	// in POST /iam/register (ADR-0165). Loopback http and custom schemes are
	// always allowed; empty allows no https host.
	MCPRegistrationRedirectHosts []string

	// CLIClientID registers the CLIs' public client on Hydra on every boot
	// (ADR-0166). Empty disables registration - same "empty disables" shape as
	// WebConsoleClientID, for the same reason.
	CLIClientID string
	// HydraPublicURL is Hydra's public base URL (distinct from HydraAdminURL),
	// for server-side token requests. Required alongside CLIClientID.
	HydraPublicURL string
	// HydraBrowserURL is the address browsers and CLIs reach Hydra's public
	// endpoints at, when that differs from HydraPublicURL (the in-cluster
	// address). Empty means both are the same (IAM_ADMIN_HYDRA_BROWSER_URL).
	HydraBrowserURL string
	// GatewayEndpoint / OperatorGatewayEndpoint are the gRPC gateway
	// addresses (host:port) the tenant and operator CLIs dial. They are
	// published by GET /iam/device/config so a CLI profile needs only this
	// instance's public URL (IMP-46). Each is optional
	// (IAM_ADMIN_GATEWAY_ENDPOINT / IAM_ADMIN_OPERATOR_GATEWAY_ENDPOINT).
	GatewayEndpoint         string
	OperatorGatewayEndpoint string

	// HydraClientID/HydraClientSecret authenticate IAM Admin itself as its
	// own trusted ServiceAccount via Hydra's Client Credentials Grant
	// (mirrors cmd/project-admin/config.go's identically-shaped
	// HydraClientID/HydraClientSecret) - dialServiceOperator
	// (InitializeServiceCatalog -> DescribeCatalog, ADR-0029) attaches the
	// resulting bearer token to every call, since ServiceOperatorService now
	// sits behind deploy/helm/traefik/dynamic's internal-entryPoint ForwardAuth chain.
	// That ServiceAccount must be registered in trusted_system_services
	// (RegisterTrustedSystemService, via Operator Console like any other
	// trusted service) for the target's pkg/caller guard to accept
	// it. Empty disables InitializeServiceCatalog - mirrors CLIClientID's
	// "empty disables" shape, since not every deployment needs it wired up
	// immediately. The token URL is derived from HydraPublicURL (below),
	// the same "+/oauth2/token" derivation the device bridge already uses -
	// no separate env var for it.
	HydraClientID     string
	HydraClientSecret string

	// OrganizationPlatformAdminAddr is
	// OrganizationPlatformAdminService's address (ADR-0058's 2026-09-25
	// 追記 2件目): in production this is Traefik's internal-only entryPoint
	// routed to cmd/organization-admin's PlatformHTTPAddr listener, never
	// Organization Service's public OrganizationService port directly.
	// Empty (the default) turns the bootstrap-operator platform-Organization
	// membership grant off - mirrors AuditWriterAddr/NotificationWorkerAddr's
	// "empty disables" shape, since not every deployment boots iam-admin
	// with organization-admin already reachable. When set, the call is
	// authenticated with HydraClientID/HydraClientSecret, the same trusted
	// ServiceAccount Audit/Notification sending already use (ADR-0049's
	// claim-based trust is not audience-scoped, mirroring
	// cmd/project-admin's dialOrganizationPlatformAdmin).
	OrganizationPlatformAdminAddr string

	// ApplicationPlatformAddr is ApplicationPlatformService's address:
	// application-admin's internal-only listener, never its public
	// ApplicationService port. Empty (the default) leaves the
	// WorkloadIdentityBinding RPCs Unimplemented. When set it also requires
	// workload identity to be enabled (the bindings register Hydra trust) and
	// the Hydra client above, which authenticates the ownership check as IAM
	// Admin's own trusted ServiceAccount.
	ApplicationPlatformAddr string

	// FunctionPlatformAddr is FunctionPlatformService's address: function-admin's
	// internal-only listener. Empty (the default) leaves binding a Function
	// Unimplemented while Applications still work. It rides on the
	// WorkloadIdentityBinding RPCs, so it requires ApplicationPlatformAddr.
	FunctionPlatformAddr string

	// NATSURL is the NATS JetStream server IAM Admin subscribes to for Project
	// lifecycle state (ADR-0090). Empty (the default) turns the subscriber off,
	// like audit and notifications. NATSReplicas is the replica count of the
	// stream it ensures: 1 for a single dev node, 3 in production (ADR-0045).
	NATSURL      string
	NATSReplicas int

	// AuthzNodeAgentSocketPath/AuthzFallbackAddr configure IAM Admin's
	// pkg/authz.Client (docs/todo/iam-implementation-todo.md "IAM Admin自身の
	// RPCに認可チェックが一つも存在しない"): CheckPermission is dialed
	// against the local Node Agent's UDS first, falling back to IAM Authz
	// directly if that socket is unreachable (design doc 6.6). The socket
	// path env var is intentionally not IAM_ADMIN-prefixed - it names a
	// node-local resource shared by every pkg/authz.Dial caller on the same
	// node, not something specific to IAM Admin (.env.example's own comment
	// on cmd/iam-nodeagent).
	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// AuditWriterAddr is audit-writer's gRPC address. Empty (the default) turns
	// audit recording off. When set, IAM Admin sends its events authenticated
	// with HydraClientID/HydraClientSecret for the ingest audience (ADR-0050),
	// so that ServiceAccount must be registered as a trusted system service
	// (docs/guides/RUNBOOK.md "Adding an ingest sender").
	AuditWriterAddr string
	// AuditSourceService is the source_service IAM Admin sends. The writer
	// compares it, exactly, with the service_name the Operator registered the
	// trusted ServiceAccount under, so it is not the OTel service name
	// ("iam-admin"). Default: defaultAuditSourceService.
	AuditSourceService string

	// NotificationWorkerAddr is notification-worker's gRPC address
	// (notification-service-design.md 3章, docs/todo/notification-service-implementation-todo.md
	// Phase 7). Empty (the default) turns notification publishing off. When
	// set, IAM Admin sends AccessRequest decision events authenticated with
	// HydraClientID/HydraClientSecret for platformevents.IngestAudience - the
	// same trusted ServiceAccount AuditWriterAddr uses, now granted both
	// ingest audiences (see docs/todo/notification-service-implementation-todo.md's
	// resolved multi-audience gap), so no separate registration step is
	// needed beyond what audit already requires.
	NotificationWorkerAddr string
	// NotificationSourceService is the source_service IAM Admin sends to
	// notification-worker. Mirrors AuditSourceService exactly (same registered
	// ServiceAccount, same name): the worker compares it with the
	// service_name the Operator registered the trusted ServiceAccount under,
	// not the OTel service name. Default: defaultAuditSourceService.
	NotificationSourceService string

	// WorkloadIdentity enables ExchangeWorkloadIdentityToken (ADR-0063/0067).
	// Zero value (empty ProjectPlatformAddr) leaves the endpoint unregistered.
	WorkloadIdentity workloadIdentityConfig

	// ShutdownTimeout bounds how long SIGTERM/SIGINT waits for in-flight
	// requests to finish before the connections are closed. Keep it below the
	// pod's terminationGracePeriodSeconds, together with recorderlife.ShutdownTimeout
	// (the queued-event flush that follows the drain).
	ShutdownTimeout time.Duration
}

// workloadIdentityConfig is the opt-in wiring of ExchangeWorkloadIdentityToken.
// The endpoint is served without a Bearer token (the projected ServiceAccount
// token is the credential), so a partially set group fails boot rather than
// running with an empty audience or client secret.
type workloadIdentityConfig struct {
	// ProjectPlatformAddr is ProjectPlatformAdminService's address:
	// project-admin's internal-only listener. IAM reads the workload cluster
	// list from it (ADR-0097): each cluster's OIDC issuer and the public URL of
	// its JWKS, from which projected tokens are verified. It is authenticated
	// as IAM Admin's own trusted ServiceAccount (the Hydra client above).
	ProjectPlatformAddr string
	// Audience is the platform-wide aud projected into workload tokens. It is
	// derived from IAM_ADMIN_HYDRA_PUBLIC_URL: Hydra's jwt-bearer grant requires
	// the assertion's aud to be Hydra's own token URL (RFC 7523), and a projected
	// token carries one aud, so any other value makes every exchange fail. Only
	// where iam-admin reaches Hydra by a different name than Hydra's own
	// urls.self.public does IAM_ADMIN_WORKLOAD_IDENTITY_AUDIENCE replace it.
	// The orchestrator's PLATFORM_WORKLOAD_IDENTITY_AUDIENCE must be set to this same URL.
	Audience string
	// ClientID/ClientSecret authenticate to Hydra for the JWT Bearer grant.
	// The client must be allowed the urn:ietf:params:oauth:grant-type:jwt-bearer grant.
	ClientID     string
	ClientSecret string
	// TrustSyncInterval is how often Hydra's JWT Bearer grants are reconciled
	// with every cluster issuer's current signing keys (ADR-0067 addendum), so a
	// Kubernetes key rotation does not strand existing bindings.
	TrustSyncInterval time.Duration
	// PullAudience is the aud the kubelet credential provider requests on a Pod's
	// token for an image pull (ADR-0132). Empty (the default) leaves
	// IamPlatformAdminService.ResolveProjectAgent Unimplemented. It must differ
	// from Audience, or a pull token could be exchanged for a Minerva token.
	PullAudience string
	// ClusterCAFile is a PEM bundle of the workload clusters' kube-apiserver CAs, added to the
	// system roots for their JWKS fetch (IAM_ADMIN_CLUSTER_CA_FILE). Empty where every
	// jwks_url is publicly certified or plain HTTP (the dev stack's proxy).
	ClusterCAFile string
	// ClusterJWKSAllowHTTP lets the workload clusters' jwks_url be plain HTTP
	// (IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP). Off by default: whoever can write the cluster
	// list chooses the keys IAM trusts, and a plain-HTTP fetch can be tampered with on the
	// path. Only the dev stack, whose clusters publish keys through an in-cluster proxy, sets it.
	ClusterJWKSAllowHTTP bool
}

// defaultTrustSyncInterval bounds how long a rotated key stays untrusted by Hydra.
const defaultTrustSyncInterval = 5 * time.Minute

func (c workloadIdentityConfig) Enabled() bool { return c.ProjectPlatformAddr != "" }

// defaultShutdownTimeout matches cmd/audit-admin's default.
const defaultShutdownTimeout = 20 * time.Second

// defaultAuditSourceService is the service_name IAM Admin's ServiceAccount is
// registered under as a trusted system service: the same name IAM registers its
// permission catalog under (iamServiceName in services/iam/admin).
const defaultAuditSourceService = "iam"

func loadConfig() (config, error) {
	cfg := config{
		DatabaseURL: os.Getenv("IAM_ADMIN_DATABASE_URL"),
		HTTPAddr:    envOrDefault("IAM_ADMIN_HTTP_ADDR", ":8081"),
		// :8083, not :8082 - that's PROJECT_ADMIN_HTTP_ADDR's own default
		// (cmd/project-admin/config.go), and local dev runs both processes
		// on the same host (Procfile) at their env defaults. Project Admin's
		// own second listener, ServiceOperatorHTTPAddr (ADR-0029), defaults
		// to :8084 for the same reason - keep it there, not here.
		PlatformHTTPAddr:      envOrDefault("IAM_ADMIN_PLATFORM_HTTP_ADDR", ":8083"),
		ValkeyAddr:            os.Getenv("IAM_ADMIN_VALKEY_ADDR"),
		ValkeyUsername:        os.Getenv("IAM_ADMIN_VALKEY_USERNAME"),
		ValkeyPassword:        os.Getenv("IAM_ADMIN_VALKEY_PASSWORD"),
		HydraAdminURL:         os.Getenv("IAM_ADMIN_HYDRA_ADMIN_URL"),
		LoginRedirectURL:      os.Getenv("IAM_ADMIN_LOGIN_REDIRECT_URL"),
		LoginProvidersJSON:    os.Getenv("IAM_ADMIN_LOGIN_PROVIDERS"),
		SecretEncryptionKeys:  os.Getenv("IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF"),
		LoginAllowInsecureIdP: os.Getenv("IAM_ADMIN_LOGIN_ALLOW_INSECURE_IDP") == "true",

		BootstrapOperatorEmail:    os.Getenv("IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL"),
		BootstrapOperatorProvider: os.Getenv("IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER"),

		WebConsoleClientID:               os.Getenv("IAM_ADMIN_WEB_CONSOLE_CLIENT_ID"),
		WebConsoleRedirectURLs:           splitCommaList(os.Getenv("IAM_ADMIN_WEB_CONSOLE_REDIRECT_URLS")),
		WebConsolePostLogoutRedirectURLs: splitCommaList(os.Getenv("IAM_ADMIN_WEB_CONSOLE_POST_LOGOUT_REDIRECT_URLS")),

		OperatorConsoleClientID:     os.Getenv("IAM_ADMIN_OPERATOR_CONSOLE_CLIENT_ID"),
		OperatorConsoleRedirectURLs: splitCommaList(os.Getenv("IAM_ADMIN_OPERATOR_CONSOLE_REDIRECT_URLS")),

		MCPRegistrationRedirectHosts:          splitCommaList(os.Getenv("IAM_ADMIN_MCP_REGISTRATION_REDIRECT_HOSTS")),
		OperatorConsolePostLogoutRedirectURLs: splitCommaList(os.Getenv("IAM_ADMIN_OPERATOR_CONSOLE_POST_LOGOUT_REDIRECT_URLS")),

		CLIClientID:     os.Getenv("IAM_ADMIN_CLI_CLIENT_ID"),
		HydraPublicURL:  os.Getenv("IAM_ADMIN_HYDRA_PUBLIC_URL"),
		HydraBrowserURL: os.Getenv("IAM_ADMIN_HYDRA_BROWSER_URL"),

		GatewayEndpoint:         os.Getenv("IAM_ADMIN_GATEWAY_ENDPOINT"),
		OperatorGatewayEndpoint: os.Getenv("IAM_ADMIN_OPERATOR_GATEWAY_ENDPOINT"),

		HydraClientID:     os.Getenv("IAM_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret: os.Getenv("IAM_ADMIN_HYDRA_CLIENT_SECRET"),

		AuthzNodeAgentSocketPath: envOrDefault("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOrDefault("IAM_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),

		AuditWriterAddr:    os.Getenv("IAM_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService: envOrDefault("IAM_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),

		NotificationWorkerAddr:    os.Getenv("IAM_ADMIN_NOTIFICATION_WORKER_ADDR"),
		NotificationSourceService: envOrDefault("IAM_ADMIN_NOTIFICATION_SOURCE_SERVICE", defaultAuditSourceService),

		OrganizationPlatformAdminAddr: os.Getenv("IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR"),
		ApplicationPlatformAddr:       os.Getenv("IAM_ADMIN_APPLICATION_PLATFORM_ADDR"),
		FunctionPlatformAddr:          os.Getenv("IAM_ADMIN_FUNCTION_PLATFORM_ADDR"),

		NATSURL: os.Getenv("IAM_ADMIN_NATS_URL"),

		WorkloadIdentity: workloadIdentityConfig{
			ProjectPlatformAddr: os.Getenv("IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR"),
			ClientID:            os.Getenv("IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_ID"),
			ClientSecret:        os.Getenv("IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_SECRET"),
		},
	}

	if cfg.HydraPublicURL != "" {
		cfg.WorkloadIdentity.Audience = iamHydraTokenURL(cfg)
	}
	if aud := os.Getenv("IAM_ADMIN_WORKLOAD_IDENTITY_AUDIENCE"); aud != "" {
		cfg.WorkloadIdentity.Audience = aud
	}
	cfg.WorkloadIdentity.PullAudience = os.Getenv("IAM_ADMIN_WORKLOAD_IDENTITY_PULL_AUDIENCE")
	cfg.WorkloadIdentity.ClusterCAFile = os.Getenv("IAM_ADMIN_CLUSTER_CA_FILE")
	if raw := os.Getenv("IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP"); raw != "" {
		allow, err := strconv.ParseBool(raw)
		if err != nil {
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP: %w", err)
		}
		cfg.WorkloadIdentity.ClusterJWKSAllowHTTP = allow
	}
	if pull := cfg.WorkloadIdentity.PullAudience; pull != "" && pull == cfg.WorkloadIdentity.Audience {
		return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_WORKLOAD_IDENTITY_PULL_AUDIENCE must differ from the workload identity exchange audience")
	}

	natsReplicas, err := envPositiveIntOrDefault("IAM_ADMIN_NATS_REPLICAS", defaultNATSReplicas)
	if err != nil {
		return config{}, err
	}
	cfg.NATSReplicas = natsReplicas

	var missing []string
	for name, v := range map[string]string{
		"IAM_ADMIN_DATABASE_URL":              cfg.DatabaseURL,
		"IAM_ADMIN_VALKEY_ADDR":               cfg.ValkeyAddr,
		"IAM_ADMIN_HYDRA_ADMIN_URL":           cfg.HydraAdminURL,
		"IAM_ADMIN_LOGIN_REDIRECT_URL":        cfg.LoginRedirectURL,
		"IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF": cfg.SecretEncryptionKeys,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("iam-admin: missing required env vars: %v", missing)
	}

	// An email without a provider would match any enabled IdP that vouches for
	// it, so a lax-verification provider could mint a Platform Operator (CF-05).
	if cfg.BootstrapOperatorEmail != "" && cfg.BootstrapOperatorProvider == "" {
		return config{}, errors.New("iam-admin: IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL is set but IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER is not")
	}

	maxConns, err := envPositiveIntOrDefault("IAM_ADMIN_DATABASE_MAX_CONNS", defaultDatabaseMaxConns)
	if err != nil {
		return config{}, fmt.Errorf("iam-admin: %w", err)
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	pipelineMultiplex, err := envPipelineMultiplexOrDefault("IAM_ADMIN_VALKEY_PIPELINE_MULTIPLEX", defaultValkeyPipelineMultiplex)
	if err != nil {
		return config{}, fmt.Errorf("iam-admin: %w", err)
	}
	cfg.ValkeyPipelineMultiplex = pipelineMultiplex

	// The CLIs need Hydra's public address to sign in.
	if cfg.CLIClientID != "" && cfg.HydraPublicURL == "" {
		return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_CLI_CLIENT_ID is set but missing required env vars: [IAM_ADMIN_HYDRA_PUBLIC_URL]")
	}

	// HydraClientSecret/HydraPublicURL are only meaningful alongside
	// HydraClientID - required together rather than unconditionally,
	// mirroring CLIClientID's identical "opt-in trio" shape above.
	if cfg.HydraClientID != "" {
		var missingForHydraClient []string
		if cfg.HydraClientSecret == "" {
			missingForHydraClient = append(missingForHydraClient, "IAM_ADMIN_HYDRA_CLIENT_SECRET")
		}
		if cfg.HydraPublicURL == "" {
			missingForHydraClient = append(missingForHydraClient, "IAM_ADMIN_HYDRA_PUBLIC_URL")
		}
		if len(missingForHydraClient) > 0 {
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_HYDRA_CLIENT_ID is set but missing required env vars: %v", missingForHydraClient)
		}
	}

	// Audit sending needs the same Hydra client as InitializeServiceCatalog: the
	// ingest token is fetched with it. Checked only when audit is on, so a stray
	// value cannot stop a deployment that does not use it. A bad source name
	// would otherwise surface only as a growing queue and dropped events (the
	// writer refuses it and the sender resends), so it fails at startup too.
	if cfg.AuditWriterAddr != "" {
		var missingForAudit []string
		if cfg.HydraClientID == "" {
			missingForAudit = append(missingForAudit, "IAM_ADMIN_HYDRA_CLIENT_ID")
		}
		if cfg.HydraClientSecret == "" {
			missingForAudit = append(missingForAudit, "IAM_ADMIN_HYDRA_CLIENT_SECRET")
		}
		if cfg.HydraPublicURL == "" {
			missingForAudit = append(missingForAudit, "IAM_ADMIN_HYDRA_PUBLIC_URL")
		}
		if len(missingForAudit) > 0 {
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_AUDIT_WRITER_ADDR is set but missing required env vars: %v", missingForAudit)
		}
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the writer refuses any other name)", cfg.AuditSourceService)
		}
	}

	// Notification sending needs the same Hydra client as audit sending above:
	// the ingest token is fetched with it. Checked only when notifications are
	// on, so a stray value cannot stop a deployment that does not use them.
	if cfg.NotificationWorkerAddr != "" {
		var missingForNotifications []string
		if cfg.HydraClientID == "" {
			missingForNotifications = append(missingForNotifications, "IAM_ADMIN_HYDRA_CLIENT_ID")
		}
		if cfg.HydraClientSecret == "" {
			missingForNotifications = append(missingForNotifications, "IAM_ADMIN_HYDRA_CLIENT_SECRET")
		}
		if cfg.HydraPublicURL == "" {
			missingForNotifications = append(missingForNotifications, "IAM_ADMIN_HYDRA_PUBLIC_URL")
		}
		if len(missingForNotifications) > 0 {
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_NOTIFICATION_WORKER_ADDR is set but missing required env vars: %v", missingForNotifications)
		}
		if !platformevents.ValidSourceService(cfg.NotificationSourceService) {
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_NOTIFICATION_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the worker refuses any other name)", cfg.NotificationSourceService)
		}
	}

	// The bootstrap-operator platform-Organization membership grant needs
	// the same Hydra client as audit/notification sending above: the call
	// to OrganizationPlatformAdminService is authenticated with it. Checked
	// only when the addr is set, so a stray value cannot stop a deployment
	// that does not use this grant.
	if cfg.OrganizationPlatformAdminAddr != "" {
		var missingForOrganizationMembers []string
		if cfg.HydraClientID == "" {
			missingForOrganizationMembers = append(missingForOrganizationMembers, "IAM_ADMIN_HYDRA_CLIENT_ID")
		}
		if cfg.HydraClientSecret == "" {
			missingForOrganizationMembers = append(missingForOrganizationMembers, "IAM_ADMIN_HYDRA_CLIENT_SECRET")
		}
		if cfg.HydraPublicURL == "" {
			missingForOrganizationMembers = append(missingForOrganizationMembers, "IAM_ADMIN_HYDRA_PUBLIC_URL")
		}
		if len(missingForOrganizationMembers) > 0 {
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR is set but missing required env vars: %v", missingForOrganizationMembers)
		}
	}

	if cfg.FunctionPlatformAddr != "" && cfg.ApplicationPlatformAddr == "" {
		return config{}, errors.New("iam-admin: IAM_ADMIN_FUNCTION_PLATFORM_ADDR is set but IAM_ADMIN_APPLICATION_PLATFORM_ADDR is not (the WorkloadIdentityBinding RPCs need both)")
	}
	if cfg.ApplicationPlatformAddr != "" {
		var missingForApplicationPlatform []string
		for name, value := range map[string]string{
			"IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR": cfg.WorkloadIdentity.ProjectPlatformAddr,
			"IAM_ADMIN_HYDRA_CLIENT_ID":                         cfg.HydraClientID,
			"IAM_ADMIN_HYDRA_CLIENT_SECRET":                     cfg.HydraClientSecret,
			"IAM_ADMIN_HYDRA_PUBLIC_URL":                        cfg.HydraPublicURL,
		} {
			if value == "" {
				missingForApplicationPlatform = append(missingForApplicationPlatform, name)
			}
		}
		if len(missingForApplicationPlatform) > 0 {
			slices.Sort(missingForApplicationPlatform)
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_APPLICATION_PLATFORM_ADDR is set but missing required env vars: %v", missingForApplicationPlatform)
		}
	}
	if cfg.WorkloadIdentity.Enabled() {
		var missingForWorkloadIdentity []string
		for name, v := range map[string]string{
			"IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_ID":     cfg.WorkloadIdentity.ClientID,
			"IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_SECRET": cfg.WorkloadIdentity.ClientSecret,
			"IAM_ADMIN_HYDRA_PUBLIC_URL":                cfg.HydraPublicURL,
			"IAM_ADMIN_HYDRA_CLIENT_ID":                 cfg.HydraClientID,
			"IAM_ADMIN_HYDRA_CLIENT_SECRET":             cfg.HydraClientSecret,
		} {
			if v == "" {
				missingForWorkloadIdentity = append(missingForWorkloadIdentity, name)
			}
		}
		if len(missingForWorkloadIdentity) > 0 {
			slices.Sort(missingForWorkloadIdentity)
			return config{}, fmt.Errorf("iam-admin: IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR is set but missing required env vars: %v", missingForWorkloadIdentity)
		}
	}

	if cfg.WorkloadIdentity.TrustSyncInterval, err = envPositiveDuration("IAM_ADMIN_WORKLOAD_IDENTITY_TRUST_SYNC_INTERVAL", defaultTrustSyncInterval); err != nil {
		return config{}, fmt.Errorf("iam-admin: %w", err)
	}
	if cfg.ShutdownTimeout, err = envPositiveDuration("IAM_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout); err != nil {
		return config{}, fmt.Errorf("iam-admin: %w", err)
	}

	return cfg, nil
}

// hydraBrowserURL is Hydra's public API as browsers and CLIs reach it (see
// HydraBrowserURL).
func hydraBrowserURL(cfg config) string {
	if cfg.HydraBrowserURL != "" {
		return cfg.HydraBrowserURL
	}
	return cfg.HydraPublicURL
}
