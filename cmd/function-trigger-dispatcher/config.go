package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	defaultSyncInterval   = 15 * time.Second
	defaultCredentialTTL  = time.Hour
	defaultRenewBefore    = 10 * time.Minute
	defaultRetryDelay     = 30 * time.Second
	defaultCallTimeout    = 60 * time.Second
	defaultFetchWait      = 5 * time.Second
	defaultNakDelay       = 5 * time.Second
	defaultMetricsAddr    = ":8127"
	minCredentialLifetime = 2 * time.Minute
)

// config holds the dispatcher's env-derived wiring. The Kubernetes connection
// follows the standard KUBECONFIG / in-cluster resolution (pkg/kubeclient): the
// dispatcher runs in one workload cluster and serves that cluster's Functions.
type config struct {
	// PubSubAddr is PubSub Service's tenant API address (pubsub-admin). The
	// dispatcher is an ordinary subscriber there (ADR-0110).
	PubSubAddr string

	// CallAddr is the host:port every Function call is sent to instead of the
	// Function's in-cluster name (FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR): the
	// Traefik internal entryPoint as reachable from where the dispatcher runs.
	// Empty (the default, and what the Helm chart uses) calls the name directly,
	// which only resolves inside the cluster. For running outside it, in dev.
	CallAddr string

	// HydraTokenURL/HydraClientID/HydraClientSecret authenticate the dispatcher
	// as its own ServiceAccount, a member of the "function" service group, which
	// holds the pubsub subscriber role on each Project that enabled Function.
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string

	// PlatformCAFile (FUNCTION_TRIGGER_DISPATCHER_PLATFORM_CA_FILE) is the CA of the Platform's
	// workload entryPoint (pkg/platformtls). Set in a workload cluster, where PubSub and Hydra are
	// reached over TLS; empty keeps plaintext gRPC, as inside one cluster.
	PlatformCAFile string
	// NATSTLSFirst (FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST) opens NATS connections with the TLS
	// handshake instead of waiting for the server's INFO. Needed where Traefik routes the tenant
	// NATS by SNI (workload clusters); the server must accept it (handshake_first: auto).
	NATSTLSFirst bool

	SyncInterval  time.Duration
	CredentialTTL time.Duration
	RenewBefore   time.Duration
	RetryDelay    time.Duration
	CallTimeout   time.Duration
	FetchWait     time.Duration
	NakDelay      time.Duration

	// MetricsAddr serves /metrics only (FUNCTION_TRIGGER_DISPATCHER_METRICS_ADDR); Prometheus
	// reaches it by Pod annotation. The process has no other listener.
	MetricsAddr string
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		PubSubAddr:        getenv("FUNCTION_TRIGGER_DISPATCHER_PUBSUB_ADDR"),
		HydraTokenURL:     getenv("FUNCTION_TRIGGER_DISPATCHER_HYDRA_TOKEN_URL"),
		HydraClientID:     getenv("FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_ID"),
		HydraClientSecret: getenv("FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_SECRET"),
		PlatformCAFile:    getenv("FUNCTION_TRIGGER_DISPATCHER_PLATFORM_CA_FILE"),
		MetricsAddr:       defaultMetricsAddr,
	}
	if raw := getenv("FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST"); raw != "" {
		on, err := strconv.ParseBool(raw)
		if err != nil {
			return config{}, fmt.Errorf("FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST must be a boolean, got %q", raw)
		}
		cfg.NATSTLSFirst = on
	}
	if v := getenv("FUNCTION_TRIGGER_DISPATCHER_METRICS_ADDR"); v != "" {
		cfg.MetricsAddr = v
	}
	for key, value := range map[string]string{
		"FUNCTION_TRIGGER_DISPATCHER_PUBSUB_ADDR":         cfg.PubSubAddr,
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_TOKEN_URL":     cfg.HydraTokenURL,
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_ID":     cfg.HydraClientID,
		"FUNCTION_TRIGGER_DISPATCHER_HYDRA_CLIENT_SECRET": cfg.HydraClientSecret,
	} {
		if value == "" {
			return config{}, fmt.Errorf("%s is required", key)
		}
	}
	if raw := strings.TrimSpace(getenv("FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR")); raw != "" {
		host, port, err := net.SplitHostPort(raw)
		if n, convErr := strconv.Atoi(port); err != nil || host == "" || convErr != nil || n <= 0 || n > 65535 {
			return config{}, fmt.Errorf("invalid FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR %q: want host:port", raw)
		}
		cfg.CallAddr = raw
	}
	var errs []error
	duration := func(key string, def time.Duration) time.Duration {
		raw := getenv(key)
		if raw == "" {
			return def
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive duration, got %q", key, raw))
			return def
		}
		return d
	}
	cfg.SyncInterval = duration("FUNCTION_TRIGGER_DISPATCHER_SYNC_INTERVAL", defaultSyncInterval)
	cfg.CredentialTTL = duration("FUNCTION_TRIGGER_DISPATCHER_CREDENTIAL_TTL", defaultCredentialTTL)
	cfg.RenewBefore = duration("FUNCTION_TRIGGER_DISPATCHER_RENEW_BEFORE", defaultRenewBefore)
	cfg.RetryDelay = duration("FUNCTION_TRIGGER_DISPATCHER_RETRY_DELAY", defaultRetryDelay)
	cfg.CallTimeout = duration("FUNCTION_TRIGGER_DISPATCHER_CALL_TIMEOUT", defaultCallTimeout)
	cfg.FetchWait = duration("FUNCTION_TRIGGER_DISPATCHER_FETCH_WAIT", defaultFetchWait)
	cfg.NakDelay = duration("FUNCTION_TRIGGER_DISPATCHER_NAK_DELAY", defaultNakDelay)
	if err := errors.Join(errs...); err != nil {
		return config{}, err
	}
	// A credential renewed immediately after issue would loop without serving.
	if cfg.CredentialTTL-cfg.RenewBefore < minCredentialLifetime {
		return config{}, fmt.Errorf("FUNCTION_TRIGGER_DISPATCHER_CREDENTIAL_TTL (%s) minus RENEW_BEFORE (%s) must leave at least %s of use", cfg.CredentialTTL, cfg.RenewBefore, minCredentialLifetime)
	}
	return cfg, nil
}
