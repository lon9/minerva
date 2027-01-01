package main

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	defaultListenAddr      = ":8095"
	defaultShutdownTimeout = 10 * time.Second
	envPrefix              = "ALERTMANAGER_BRIDGE_"
)

// config is cmd/alertmanager-bridge's env-derived wiring. The Hydra client is a
// platform-automation service account (ADR-0125); Token is what Alertmanager
// presents to this listener.
type config struct {
	ListenAddr                    string
	NotificationPlatformAdminAddr string
	HydraTokenURL                 string
	HydraClientID                 string
	HydraClientSecret             string
	Token                         string
	ShutdownTimeout               time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		ListenAddr:                    getenv(envPrefix + "LISTEN_ADDR"),
		NotificationPlatformAdminAddr: getenv(envPrefix + "NOTIFICATION_PLATFORM_ADMIN_ADDR"),
		HydraTokenURL:                 getenv(envPrefix + "HYDRA_TOKEN_URL"),
		HydraClientID:                 getenv(envPrefix + "HYDRA_CLIENT_ID"),
		HydraClientSecret:             getenv(envPrefix + "HYDRA_CLIENT_SECRET"),
		Token:                         getenv(envPrefix + "TOKEN"),
		ShutdownTimeout:               defaultShutdownTimeout,
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = defaultListenAddr
	}

	var missing []string
	for _, name := range []string{"NOTIFICATION_PLATFORM_ADMIN_ADDR", "HYDRA_TOKEN_URL", "HYDRA_CLIENT_ID", "HYDRA_CLIENT_SECRET", "TOKEN"} {
		if getenv(envPrefix+name) == "" {
			missing = append(missing, envPrefix+name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("alertmanager-bridge: missing required env vars: %s", strings.Join(missing, ", "))
	}

	if u, err := url.Parse(cfg.HydraTokenURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return config{}, fmt.Errorf("alertmanager-bridge: %sHYDRA_TOKEN_URL %q must be an absolute http(s) URL", envPrefix, cfg.HydraTokenURL)
	}
	// svcauth.Dial takes a gRPC target; a scheme only fails at the first RPC.
	if strings.Contains(cfg.NotificationPlatformAdminAddr, "://") {
		return config{}, fmt.Errorf("alertmanager-bridge: %sNOTIFICATION_PLATFORM_ADMIN_ADDR %q must be host:port, not a URL", envPrefix, cfg.NotificationPlatformAdminAddr)
	}

	if raw := getenv(envPrefix + "SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("alertmanager-bridge: invalid %sSHUTDOWN_TIMEOUT %q: must be a positive duration such as 10s", envPrefix, raw)
		}
		cfg.ShutdownTimeout = d
	}
	return cfg, nil
}
