package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/lon9/minerva/pkg/envconfig"
)

// defaultSocketPath is where the Node Agent listens locally when
// IAM_NODEAGENT_SOCKET_PATH is unset. Production uses
// deploy/helm/iam-nodeagent's socketDir (default /var/run/minerva) mounted
// via hostPath; that path is usually not writable by an unprivileged local
// dev process, so this default lives under the OS temp dir instead. Set
// IAM_NODEAGENT_SOCKET_PATH (and pkg/authz's caller's UDS path) to
// /var/run/minerva/authz.sock to mirror production's exact path.
const defaultSocketPath = "/tmp/minerva-iam-authz.sock"

// defaultCacheSize and defaultCacheTTL match design doc 6.5's production L1
// cache sizing (TTL 5s / LRU capacity 100k entries) so local dev behaves the
// same as production unless a developer deliberately overrides it.
const (
	// Project Service reports an enablement ACTIVE 5s after IAM applied it
	// (enablementSettle), so a longer TTL here outlives that report.
	defaultCacheSize = 100_000
	defaultCacheTTL  = 5 * time.Second
)

// defaultMetricsAddr is iam-nodeagent's own /metrics listener (design doc
// 15章 Phase 3: this service has no other HTTP listener - gRPC only, over
// UDS - unlike iam-authz/iam-admin/project-admin, which add /metrics to an
// existing mux). Port follows the other services' HTTPAddr sequence
// (iam-authz :8080, iam-admin :8081/:8083, project-admin :8082/:8084).
const defaultMetricsAddr = ":8085"

// config holds cmd/iam-nodeagent's env-derived wiring: which real IAM Authz
// to forward L1 misses to (BackendAddr - the same target other services
// reach directly today, e.g. IAM_AUTHZ_GRPC_ADDR's default localhost:9095 in
// local dev), where to publish the Node Agent's own UDS listener
// (SocketPath), and the L1 cache's sizing.
type config struct {
	BackendAddr string
	SocketPath  string
	CacheSize   int
	// Project Service reports an enablement ACTIVE 5s after IAM applied it
	// (enablementSettle), so a longer TTL here outlives that report.
	CacheTTL    time.Duration
	MetricsAddr string
	// BackendTLS is nil for a plaintext backend (same cluster); see tls.go.
	BackendTLS *backendTLS
}

func loadConfig() (config, error) {
	backendAddr := os.Getenv("IAM_NODEAGENT_BACKEND_ADDR")
	if backendAddr == "" {
		return config{}, fmt.Errorf("iam-nodeagent: missing required env var: IAM_NODEAGENT_BACKEND_ADDR")
	}

	cacheSize := defaultCacheSize
	if v := os.Getenv("IAM_NODEAGENT_CACHE_SIZE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return config{}, fmt.Errorf("iam-nodeagent: invalid IAM_NODEAGENT_CACHE_SIZE %q: must be a positive integer", v)
		}
		cacheSize = n
	}

	cacheTTL := defaultCacheTTL
	if v := os.Getenv("IAM_NODEAGENT_CACHE_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("iam-nodeagent: invalid IAM_NODEAGENT_CACHE_TTL %q: %w", v, err)
		}
		cacheTTL = d
	}

	backendTLS, err := loadBackendTLS()
	if err != nil {
		return config{}, err
	}

	return config{
		BackendAddr: backendAddr,
		BackendTLS:  backendTLS,
		SocketPath:  envOrDefault("IAM_NODEAGENT_SOCKET_PATH", defaultSocketPath),
		CacheSize:   cacheSize,
		CacheTTL:    cacheTTL,
		MetricsAddr: envOrDefault("IAM_NODEAGENT_METRICS_ADDR", defaultMetricsAddr),
	}, nil
}

func envOrDefault(key, def string) string {
	return envconfig.OrDefault(key, def)
}
