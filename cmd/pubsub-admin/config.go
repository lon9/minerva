package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/envconfig"
	"github.com/lon9/minerva/pkg/natsaccount"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/services/pubsub"
)

const (
	// Distinct from every other cmd/ process's default port (local dev runs
	// them all on one host).
	defaultHTTPAddr                = ":8113"
	defaultServiceOperatorHTTPAddr = ":8114"

	defaultShutdownTimeout = 20 * time.Second
	defaultDatabaseConns   = 5

	// defaultAuditSourceService is the service_name PubSub Service is
	// registered under for audit-writer ingest.
	defaultAuditSourceService = "pubsub"

	defaultOperatorKeyRef = "operator"
	defaultKeyNamespace   = "pubsub"

	// Provisional per-Project quota (docs/todo/pubsub-service-implementation-todo.md
	// "着手前に決めること"); the Account caps are derived from it.
	defaultMaxTopics        = 20
	defaultMaxSubscriptions = 100

	// Provisional Account caps that do not follow the quota.
	defaultMaxConnections  = 100
	defaultMaxPayloadBytes = 8 << 20
	defaultMaxDiskBytes    = 10 << 30
)

// config holds cmd/pubsub-admin's env-derived wiring.
type config struct {
	DatabaseURL      string
	DatabaseMaxConns int32

	HTTPAddr string
	// ServiceOperatorHTTPAddr serves ServiceOperatorService (ADR-0029), which
	// is guarded by platform status claims alone: it must never sit behind
	// the public Traefik entrypoint HTTPAddr is exposed through.
	ServiceOperatorHTTPAddr string

	// NATSURL is the Tenant NATS cluster pubsub-admin itself connects to;
	// NATSSystemCreds is the system account user's .creds file.
	NATSURL         string
	NATSSystemCreds string
	// PublicNATSURL is the endpoint returned with issued credentials.
	PublicNATSURL string
	// NATSReplicas is the Stream replica count. Zero (unset) keeps the
	// backend default for the 3-node Tenant cluster; a single-node local NATS
	// needs 1, because it rejects any Stream with more replicas.
	NATSReplicas int

	// KeyNamespace is the Kubernetes namespace whose Secrets hold the NATS
	// signing seeds; OperatorKeyRef names the operator seed's Secret.
	KeyNamespace   string
	OperatorKeyRef string

	AuthzNodeAgentSocketPath string
	AuthzFallbackAddr        string

	// ProjectPlatformAdminAddr is ProjectPlatformAdminService's address, asked
	// whether the Task of a create is open (ADR-0157). Empty refuses a task_id.
	ProjectPlatformAdminAddr string
	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate PubSub
	// Service to audit-writer and notification-worker; they are read only when
	// AuditWriterAddr or NotificationWorkerAddr is set.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	// AuditWriterAddr is audit-writer's gRPC address. Empty (the default)
	// turns audit recording off.
	AuditWriterAddr string
	// AuditSourceService is the source_service sent to audit-writer; it must
	// match the name the service is registered under there.
	AuditSourceService string

	// NotificationWorkerAddr is notification-worker's gRPC address. Empty (the
	// default) turns notification publishing off. NotificationSourceService
	// must match the registered ServiceAccount's service name.
	NotificationWorkerAddr    string
	NotificationSourceService string

	Quota         pubsub.ProjectQuota
	AccountLimits natsaccount.AccountLimits
	// AccountMaxDiskBytes is the storage one Project's Topics may take, counting every replica.
	AccountMaxDiskBytes int64

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		DatabaseURL:               getenv("PUBSUB_ADMIN_DATABASE_URL"),
		HTTPAddr:                  envOr("PUBSUB_ADMIN_HTTP_ADDR", defaultHTTPAddr),
		ServiceOperatorHTTPAddr:   envOr("PUBSUB_ADMIN_SERVICE_OPERATOR_HTTP_ADDR", defaultServiceOperatorHTTPAddr),
		NATSURL:                   getenv("PUBSUB_ADMIN_NATS_URL"),
		NATSSystemCreds:           getenv("PUBSUB_ADMIN_NATS_SYSTEM_CREDS"),
		PublicNATSURL:             getenv("PUBSUB_ADMIN_PUBLIC_NATS_URL"),
		KeyNamespace:              envOr("PUBSUB_ADMIN_KEY_NAMESPACE", defaultKeyNamespace),
		OperatorKeyRef:            envOr("PUBSUB_ADMIN_OPERATOR_KEY_REF", defaultOperatorKeyRef),
		AuthzNodeAgentSocketPath:  envOr("IAM_NODEAGENT_SOCKET_PATH", "/tmp/minerva-iam-authz.sock"),
		AuthzFallbackAddr:         envOr("PUBSUB_ADMIN_AUTHZ_FALLBACK_ADDR", "localhost:9095"),
		ProjectPlatformAdminAddr:  getenv("PUBSUB_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:             getenv("PUBSUB_ADMIN_HYDRA_TOKEN_URL"),
		HydraClientID:             getenv("PUBSUB_ADMIN_HYDRA_CLIENT_ID"),
		HydraClientSecret:         getenv("PUBSUB_ADMIN_HYDRA_CLIENT_SECRET"),
		AuditWriterAddr:           getenv("PUBSUB_ADMIN_AUDIT_WRITER_ADDR"),
		AuditSourceService:        envOr("PUBSUB_ADMIN_AUDIT_SOURCE_SERVICE", defaultAuditSourceService),
		NotificationWorkerAddr:    getenv("PUBSUB_ADMIN_NOTIFICATION_WORKER_ADDR"),
		NotificationSourceService: envOr("PUBSUB_ADMIN_NOTIFICATION_SOURCE_SERVICE", defaultAuditSourceService),
	}

	var missing []string
	for _, name := range []string{
		"PUBSUB_ADMIN_DATABASE_URL", "PUBSUB_ADMIN_NATS_URL",
		"PUBSUB_ADMIN_NATS_SYSTEM_CREDS", "PUBSUB_ADMIN_PUBLIC_NATS_URL",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("pubsub-admin: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if cfg.AuditWriterAddr != "" && !auditlog.ValidSourceService(cfg.AuditSourceService) {
		return config{}, fmt.Errorf("pubsub-admin: PUBSUB_ADMIN_AUDIT_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the writer refuses any other name)", cfg.AuditSourceService)
	}

	// Like the audit writer, the worker refuses a bad source_service and the
	// sender resends refused batches: fail at startup, not as a growing queue.
	if cfg.NotificationWorkerAddr != "" && !platformevents.ValidSourceService(cfg.NotificationSourceService) {
		return config{}, fmt.Errorf("pubsub-admin: PUBSUB_ADMIN_NOTIFICATION_SOURCE_SERVICE %q must be a lowercase service name of 1-63 characters: letters, digits and hyphens, not starting with a hyphen (the worker refuses any other name)", cfg.NotificationSourceService)
	}

	maxTopics, err := positiveInt(getenv, "PUBSUB_ADMIN_MAX_TOPICS", defaultMaxTopics)
	if err != nil {
		return config{}, err
	}
	maxSubs, err := positiveInt(getenv, "PUBSUB_ADMIN_MAX_SUBSCRIPTIONS", defaultMaxSubscriptions)
	if err != nil {
		return config{}, err
	}
	conns, err := positiveInt(getenv, "PUBSUB_ADMIN_DATABASE_MAX_CONNS", defaultDatabaseConns)
	if err != nil {
		return config{}, err
	}
	cfg.DatabaseMaxConns = int32(conns)
	if getenv("PUBSUB_ADMIN_NATS_REPLICAS") != "" {
		if cfg.NATSReplicas, err = positiveInt(getenv, "PUBSUB_ADMIN_NATS_REPLICAS", 0); err != nil {
			return config{}, err
		}
	}
	// The storage one Project's Topics may take, counting every replica. Only pubsub-admin
	// enforces it (natsaccount sets no disk limit on the Account).
	maxDisk := int64(defaultMaxDiskBytes)
	if raw := getenv("PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES"); raw != "" {
		replicas := cfg.NATSReplicas
		if replicas == 0 {
			replicas = pubsub.DefaultStreamReplicas
		}
		smallest := pubsub.DefaultTopicLimits().MaxBytes * int64(replicas)
		if maxDisk, err = strconv.ParseInt(raw, 10, 64); err != nil || maxDisk < smallest {
			return config{}, fmt.Errorf("pubsub-admin: invalid PUBSUB_ADMIN_ACCOUNT_MAX_DISK_BYTES %q: "+
				"must be at least %d, a Topic created without max_bytes on %d replicas", raw, smallest, replicas)
		}
	}
	cfg.Quota = pubsub.ProjectQuota{MaxTopics: maxTopics, MaxSubscriptions: maxSubs}
	cfg.AccountLimits = natsaccount.AccountLimits{
		MaxConnections:  defaultMaxConnections,
		MaxPayloadBytes: defaultMaxPayloadBytes,
		MaxStreams:      int64(maxTopics),
		MaxConsumers:    int64(maxSubs),
	}

	cfg.AccountMaxDiskBytes = maxDisk

	shutdownTimeout, err := env.PositiveDuration("PUBSUB_ADMIN_SHUTDOWN_TIMEOUT", defaultShutdownTimeout)
	if err != nil {
		return config{}, fmt.Errorf("pubsub-admin: %w", err)
	}
	cfg.ShutdownTimeout = shutdownTimeout
	return cfg, nil
}

func positiveInt(getenv func(string) string, key string, def int) (int, error) {
	raw := getenv(key)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("pubsub-admin: invalid %s %q: must be a positive integer", key, raw)
	}
	return n, nil
}
