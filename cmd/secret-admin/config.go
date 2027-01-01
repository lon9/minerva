package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/services/secret"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host).
	defaultHTTPAddr                = ":8130"
	defaultServiceOperatorHTTPAddr = ":8131"

	defaultShutdownTimeout = 20 * time.Second
	defaultDatabaseConns   = 10
	defaultPurgeInterval   = time.Hour
	// defaultAuditSourceService is the service_name Secret Service is registered
	// under as a trusted system service; audit-writer compares it exactly.
	defaultAuditSourceService = "secret"
)

// config holds cmd/secret-admin's env-derived wiring.
type config struct {
	DatabaseURL      string
	DatabaseMaxConns int32

	// HTTPAddr serves SecretService behind Traefik. It trusts ForwardAuth's
	// principal headers, so only Traefik may reach it.
	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029) and must
	// never sit behind the public entrypoint.
	ServiceOperatorHTTPAddr string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// SecretEncryptionKeys (SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF) is the
	// secretbox key spec "<id>=<secret ref>[,...]" that seals every value; the
	// first entry is the active key. It is not shared with any other service.
	SecretEncryptionKeys string

	Limits        secret.Limits
	AccessRate    float64
	AccessBurst   int
	PurgeInterval time.Duration

	// AuditWriterAddr is audit-writer's gRPC address; empty turns audit
	// recording off. The Hydra credential is this service's own trusted
	// ServiceAccount, used only to send audit events.
	AuditWriterAddr    string
	AuditSourceService string
	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address, asked
	// whether the Task of a create is open (ADR-0157). Empty refuses a task_id.
	ProjectPlatformAdminAddr string
	HydraTokenURL            string
	HydraClientID            string
	HydraClientSecret        string

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		DatabaseURL:              getenv("SECRET_ADMIN_DATABASE_URL"),
		HTTPAddr:                 envOr("SECRET_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:  envOr("SECRET_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		AuthzNodeAgentSocketPath: envOr("IAM_NODEAGENT_SOCKET_PATH", "/tmp/minerva-iam-authz.sock"),
		AuthzFallbackAddr:        envOr("SECRET_ADMIN_AUTHZ_FALLBACK_ADDR", "localhost:9095"),
		SecretEncryptionKeys:     getenv("SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF"),
		AuditWriterAddr:          getenv("SECRET_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:       envOr("SECRET_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		ProjectPlatformAdminAddr: getenv("SECRET_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:            getenv("SECRET_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("SECRET_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("SECRET_ADMIN_HYDRA_CLIENT_SECRET"),
		Limits:                   secret.DefaultLimits,
		AccessRate:               secret.DefaultAccessRate,
		AccessBurst:              secret.DefaultAccessBurst,
		PurgeInterval:            defaultPurgeInterval,
		ShutdownTimeout:          defaultShutdownTimeout,
	}

	required := []string{"SECRET_ADMIN_DATABASE_URL", "SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF"}
	if cfg.AuditWriterAddr != "" {
		required = append(required, "SECRET_ADMIN_HYDRA_TOKEN_URL", "SECRET_ADMIN_HYDRA_CLIENT_ID", "SECRET_ADMIN_HYDRA_CLIENT_SECRET")
		if !auditlog.ValidSourceService(cfg.AuditSourceService) {
			return config{}, fmt.Errorf("secret-admin: SECRET_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name", cfg.AuditSourceService)
		}
	}
	var missing []string
	for _, name := range required {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("secret-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	conns := defaultDatabaseConns
	for name, target := range map[string]*int{
		"SECRET_ADMIN_DATABASE_MAX_CONNS":      &conns,
		"SECRET_ADMIN_MAX_SECRETS_PER_PROJECT": &cfg.Limits.MaxSecretsPerProject,
		"SECRET_ADMIN_MAX_VERSIONS_PER_SECRET": &cfg.Limits.MaxVersionsPerSecret,
		"SECRET_ADMIN_MAX_VALUE_BYTES":         &cfg.Limits.MaxValueBytes,
		"SECRET_ADMIN_ACCESS_BURST":            &cfg.AccessBurst,
	} {
		if raw := getenv(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 || n > math.MaxInt32 {
				return config{}, fmt.Errorf("secret-admin: invalid %s %q: must be a positive integer", name, raw)
			}
			*target = n
		}
	}
	cfg.DatabaseMaxConns = int32(conns)

	for name, target := range map[string]*time.Duration{
		"SECRET_ADMIN_DELETE_GRACE":     &cfg.Limits.DeleteGrace,
		"SECRET_ADMIN_PURGE_INTERVAL":   &cfg.PurgeInterval,
		"SECRET_ADMIN_SHUTDOWN_TIMEOUT": &cfg.ShutdownTimeout,
	} {
		if raw := getenv(name); raw != "" {
			d, err := time.ParseDuration(raw)
			if err != nil || d <= 0 {
				return config{}, fmt.Errorf("secret-admin: invalid %s %q: must be a positive duration such as 30s", name, raw)
			}
			*target = d
		}
	}

	if raw := getenv("SECRET_ADMIN_ACCESS_RATE_PER_SECOND"); raw != "" {
		r, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(r) || math.IsInf(r, 0) || r <= 0 {
			return config{}, fmt.Errorf("secret-admin: invalid SECRET_ADMIN_ACCESS_RATE_PER_SECOND %q: must be a positive number", raw)
		}
		cfg.AccessRate = r
	}
	return cfg, nil
}
