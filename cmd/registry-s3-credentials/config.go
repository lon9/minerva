package main

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/envconfig"
)

const (
	// defaultListenAddr is what zot's AWS_CONTAINER_CREDENTIALS_FULL_URI points
	// at (deploy/helm/zot). The Pod has its own network namespace, so the
	// port cannot clash with another cmd/ process.
	defaultListenAddr      = "127.0.0.1:8080"
	defaultShutdownTimeout = 10 * time.Second
)

// config holds cmd/registry-s3-credentials's env-derived wiring. The Hydra
// client is registry-admin's: the bucket namespace follows the verified
// service name (ADR-0093 Decision 3).
type config struct {
	// ListenAddr is always a loopback address: the endpoint has no
	// authorization (ADR-0093 Decision 4).
	ListenAddr string

	StoragePlatformAdminAddr string
	HydraTokenURL            string
	HydraClientID            string
	HydraClientSecret        string

	ShutdownTimeout time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	env := envconfig.From(getenv)
	envOr := env.OrDefault
	cfg := config{
		ListenAddr:               envOr("REGISTRY_S3_CREDENTIALS_LISTEN_ADDR", defaultListenAddr),
		StoragePlatformAdminAddr: getenv("REGISTRY_S3_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:            getenv("REGISTRY_S3_CREDENTIALS_HYDRA_TOKEN_URL"),
		HydraClientID:            getenv("REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_ID"),
		HydraClientSecret:        getenv("REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_SECRET"),
	}

	var missing []string
	for _, name := range []string{
		"REGISTRY_S3_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR",
		"REGISTRY_S3_CREDENTIALS_HYDRA_TOKEN_URL",
		"REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_ID",
		"REGISTRY_S3_CREDENTIALS_HYDRA_CLIENT_SECRET",
	} {
		if getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("registry-s3-credentials: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if err := requireHTTPURL("REGISTRY_S3_CREDENTIALS_HYDRA_TOKEN_URL", cfg.HydraTokenURL); err != nil {
		return config{}, err
	}
	if err := requireHostPort("REGISTRY_S3_CREDENTIALS_STORAGE_PLATFORM_ADMIN_ADDR", cfg.StoragePlatformAdminAddr); err != nil {
		return config{}, err
	}
	if err := requireLoopbackAddr("REGISTRY_S3_CREDENTIALS_LISTEN_ADDR", cfg.ListenAddr); err != nil {
		return config{}, err
	}

	cfg.ShutdownTimeout = defaultShutdownTimeout
	if raw := getenv("REGISTRY_S3_CREDENTIALS_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("registry-s3-credentials: invalid REGISTRY_S3_CREDENTIALS_SHUTDOWN_TIMEOUT %q: must be a positive duration such as 10s", raw)
		}
		cfg.ShutdownTimeout = d
	}
	return cfg, nil
}

func requireHTTPURL(name, value string) error {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("registry-s3-credentials: %s %q must be an absolute http(s) URL", name, value)
	}
	return nil
}

// requireHostPort rejects a URL: svcauth.Dial takes a gRPC target, and a scheme
// in it only fails at the first RPC ("too many colons in address").
func requireHostPort(name, addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" || strings.Contains(addr, "/") {
		return fmt.Errorf("registry-s3-credentials: %s %q must be host:port such as storage-admin.paas-storage.svc:8102, not a URL", name, addr)
	}
	return nil
}

// requireLoopbackAddr accepts only host:port with a literal loopback IP. A
// hostname is refused too: it could resolve to a non-loopback address.
func requireLoopbackAddr(name, addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("registry-s3-credentials: %s %q must be host:port with a loopback IP such as 127.0.0.1:8080: %w", name, addr, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("registry-s3-credentials: %s %q must bind a loopback IP: the endpoint has no authorization (ADR-0093 Decision 4)", name, addr)
	}
	return nil
}
