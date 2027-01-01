package main

import (
	"fmt"
	"os"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	// defaultDatabaseMaxConns is an explicit ceiling (rather than pgxpool's
	// CPU-scaled default), matching the 2026-09-09 resource-minimization
	// decision every other cmd/*-admin process follows.
	defaultDatabaseMaxConns = 5

	// defaultHTTPAddr must stay distinct from the other cmd/ processes' ports
	// (:8080-:8088, :9095-:9096) since local dev runs them on one host.
	defaultHTTPAddr = ":8089"

	// defaultPlatformHTTPAddr serves NotificationPlatformAdminService
	// (Operator-only, design doc 7章) on its own listener, the same
	// "second internal-only listener" shape as cmd/audit-admin's
	// AUDIT_ADMIN_PLATFORM_HTTP_ADDR. It must stay off the public Traefik
	// entrypoint; only the internal entrypoint may route to it.
	defaultPlatformHTTPAddr = ":8091"

	// defaultShutdownTimeout bounds how long shutdown waits for in-flight
	// requests. Together with observabilityFlushTimeout (main.go) it must fit
	// the pod's terminationGracePeriodSeconds (Kubernetes default 30s); raise
	// the grace period in the Helm values before raising this.
	defaultShutdownTimeout = 20 * time.Second

	// defaultNotificationSourceService is the service_name Notification
	// Service's own trusted ServiceAccount is registered under (permissions.go's
	// PermissionNotificationsReceive is derived from it, so it is not
	// configurable via a different default the way project-admin's
	// audit/notification source services are - it must match exactly).
	defaultNotificationSourceService = "notification"
)

// config holds cmd/notification-admin's env-derived wiring.
type config struct {
	// DatabaseURL (NOTIFICATION_ADMIN_DATABASE_URL) is Notification Service's
	// Postgres database (db/notification's schema: notification_events,
	// notification_recipients, notification_reads).
	DatabaseURL      string
	DatabaseMaxConns int32

	// ListenDatabaseURL (NOTIFICATION_ADMIN_LISTEN_DATABASE_URL, optional) is a
	// direct primary connection for the LISTEN session only. LISTEN holds a
	// connection for the process lifetime, which a transaction-mode Pooler
	// cannot serve, so it bypasses the Pooler (docs/architecture/scalability-design.md 4.2).
	// Empty: the Listener shares the main pool.
	ListenDatabaseURL string

	HTTPAddr        string
	ShutdownTimeout time.Duration

	// PlatformHTTPAddr (NOTIFICATION_ADMIN_PLATFORM_HTTP_ADDR) is the
	// listener for NotificationPlatformAdminService only. It has no
	// CheckPermission guard: its sole protection is that it is reachable
	// only through the internal entrypoint's ForwardAuth chain, plus the
	// is_operator claim check (ADR-0049).
	PlatformHTTPAddr string

	// AuthzNodeAgentSocketPath/AuthzFallbackAddr configure pkg/authz.Dial. The
	// socket path env var is deliberately not NOTIFICATION_ADMIN-prefixed: it
	// names a node-local resource shared by every pkg/authz.Dial caller on the
	// node.
	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// NotificationWorkerAddr is notification-worker's ingest gRPC address.
	// SendNotification (NotificationPlatformAdminService) publishes an
	// Operator-authored event through it exactly the same way any other
	// source service does (pkg/platformevents, ADR-0053) - Notification
	// Service is never itself a second writer of notification_events.
	// Required: without it SendNotification has nothing to call.
	NotificationWorkerAddr string
	// NotificationSourceService is the source_service SendNotification's
	// events are published as. It must equal, exactly, the service_name the
	// Operator registered the sending ServiceAccount under (see
	// docs/guides/RUNBOOK.md "Adding an ingest sender") and, separately, the
	// service_name Notification Service's own catalog is registered under
	// (permissions.go's PermissionNotificationsReceive is derived from this
	// same string) - PROJECT-scope fan-out would otherwise check a
	// permission_key nobody was ever granted. Default: defaultNotificationSourceService.
	NotificationSourceService string
	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate
	// notification-admin's publish calls via Hydra's Client Credentials Grant
	// for platformevents.IngestAudience. Deliberately the *same* trusted
	// ServiceAccount notification-worker itself already uses for its own
	// fan-out calls (that ServiceAccount just needs its Hydra OAuth2 client
	// pre-authorized for this second audience too) - admin and worker are one
	// logical Notification Service split into two processes for independent
	// scaling, not two separately-trusted services.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	// SecretEncryptionKeys (NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF) is the
	// secretbox key spec "<id>=<secret ref>[,...]" that seals destination
	// webhook URLs (ADR-0135); the first entry is the active key.
	// notification-worker needs the same keys to open them for delivery. Empty
	// turns the destination RPCs off (they answer Unimplemented).
	SecretEncryptionKeys string

	// AuditWriterAddr (NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR) is audit-writer's
	// gRPC address; empty turns audit recording off. AuditSourceService is the
	// source_service sent and must match the name registered there.
	AuditWriterAddr    string
	AuditSourceService string
}

func loadConfig() (config, error) {
	cfg := config{
		DatabaseURL:              os.Getenv("NOTIFICATION_ADMIN_DATABASE_URL"),
		ListenDatabaseURL:        os.Getenv("NOTIFICATION_ADMIN_LISTEN_DATABASE_URL"),
		HTTPAddr:                 envOrDefault("NOTIFICATION_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		PlatformHTTPAddr:         envOrDefault("NOTIFICATION_ADMIN_PLATFORM_HTTP_ADDR", defaultPlatformHTTPAddr),
		AuthzNodeAgentSocketPath: envOrDefault("IAM_NODEAGENT_SOCKET_PATH", authz.DefaultNodeAgentSocketPath),
		AuthzFallbackAddr:        envOrDefault("NOTIFICATION_ADMIN_AUTHZ_FALLBACK_ADDR", authz.DefaultFallbackAddr),

		NotificationWorkerAddr:    os.Getenv("NOTIFICATION_ADMIN_WORKER_ADDR"),
		NotificationSourceService: envOrDefault("NOTIFICATION_ADMIN_NOTIFICATION_SOURCE_SERVICE", defaultNotificationSourceService),
		HydraTokenURL:             os.Getenv("NOTIFICATION_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:             os.Getenv("NOTIFICATION_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:         os.Getenv("NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET"),

		SecretEncryptionKeys: os.Getenv("NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF"),
		AuditWriterAddr:      os.Getenv("NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:   envOrDefault("NOTIFICATION_ADMIN_AUDIT_SOURCE_SERVICE", defaultNotificationSourceService),
	}
	if cfg.DatabaseURL == "" {
		return config{}, fmt.Errorf("notification-admin: missing required env var NOTIFICATION_ADMIN_DATABASE_URL")
	}

	var missing []string
	for name, v := range map[string]string{
		"NOTIFICATION_ADMIN_WORKER_ADDR":         cfg.NotificationWorkerAddr,
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":     cfg.HydraTokenURL,
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":     cfg.HydraClientID,
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET": cfg.HydraClientSecret,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("notification-admin: missing required env vars: %v", missing)
	}
	if !platformevents.ValidSourceService(cfg.NotificationSourceService) {
		return config{}, fmt.Errorf("notification-admin: NOTIFICATION_ADMIN_NOTIFICATION_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the worker refuses any other name)", cfg.NotificationSourceService)
	}

	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("notification-admin: NOTIFICATION_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the writer refuses any other name)", cfg.AuditSourceService)
	}

	maxConns, err := envPositiveInt("NOTIFICATION_ADMIN_DATABASE_MAX_CONNS", defaultDatabaseMaxConns)
	if err != nil {
		return config{}, fmt.Errorf("notification-admin: %w", err)
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	if cfg.ShutdownTimeout, err = envPositiveDuration("NOTIFICATION_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout); err != nil {
		return config{}, fmt.Errorf("notification-admin: %w", err)
	}
	return cfg, nil
}

func envOrDefault(key, def string) string {
	return envconfig.OrDefault(key, def)
}

func envPositiveInt(key string, def int) (int, error) {
	return envconfig.PositiveInt(key, def)
}

func envPositiveDuration(key string, def time.Duration) (time.Duration, error) {
	return envconfig.PositiveDuration(key, def)
}
