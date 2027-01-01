package main

import (
	"fmt"
	"time"
)

// defaultMetricsAddr differs from orchestrator's (:9091) and build-controller's
// so every controller can run on one dev host.
const defaultMetricsAddr = ":9093"

// defaultUsageHTTPAddr is the internal-only listener of UsageSourceService
// (ADR-0123). It is not the metrics listener: that one is scraped without
// authentication, this one is reachable only through Traefik's internal
// entryPoint with ForwardAuth.
const defaultUsageHTTPAddr = ":8122"

// config holds cmd/storage-controller's env-derived wiring. The Kubernetes
// connection follows the standard KUBECONFIG / in-cluster resolution.
type config struct {
	// DeletionGracePeriod is the soft-delete window; zero defers to
	// storage.DefaultDeletionGracePeriod.
	DeletionGracePeriod time.Duration

	MetricsAddr string

	// UsageHTTPAddr serves UsageSourceService to Metering. It must stay off
	// every public entryPoint.
	UsageHTTPAddr string
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{MetricsAddr: defaultMetricsAddr, UsageHTTPAddr: defaultUsageHTTPAddr}
	if v := getenv("STORAGE_CONTROLLER_METRICS_ADDR"); v != "" {
		cfg.MetricsAddr = v
	}
	if v := getenv("STORAGE_CONTROLLER_USAGE_HTTP_ADDR"); v != "" {
		cfg.UsageHTTPAddr = v
	}

	if raw := getenv("STORAGE_CONTROLLER_DELETION_GRACE_PERIOD"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("storage-controller: invalid STORAGE_CONTROLLER_DELETION_GRACE_PERIOD %q: must be a positive duration such as 168h", raw)
		}
		cfg.DeletionGracePeriod = d
	}
	return cfg, nil
}
