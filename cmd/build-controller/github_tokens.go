package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/svcauth"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/build"
)

// githubTokensConfig is what minting a github-app GitCredential's token needs
// (ADR-0121): Application Service's ApplicationPlatformService address and the
// Hydra client the Build service authenticates with as a trusted system service.
type githubTokensConfig struct {
	ApplicationPlatformAddr string
	HydraTokenURL           string
	HydraClientID           string
	HydraClientSecret       string
}

// loadGitHubTokensConfig reads the settings. Unset means disabled (nil): Builds
// of github-app credentials then fail with GitHubInstallationUnavailable. A
// partial setting is an error so a typo cannot silently turn it off. The Hydra
// variables are shared with the log archive.
func loadGitHubTokensConfig(getenv func(string) string) (*githubTokensConfig, error) {
	cfg := &githubTokensConfig{}
	fields := []struct {
		key string
		dst *string
	}{
		{"BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR", &cfg.ApplicationPlatformAddr},
		{"BUILD_CONTROLLER_HYDRA_TOKEN_URL", &cfg.HydraTokenURL},
		{"BUILD_CONTROLLER_HYDRA_CLIENT_ID", &cfg.HydraClientID},
		{"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET", &cfg.HydraClientSecret},
	}
	if getenv(fields[0].key) == "" {
		return nil, nil
	}
	var missing []string
	for _, f := range fields {
		if *f.dst = getenv(f.key); *f.dst == "" {
			missing = append(missing, f.key)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("github app token settings need %s", strings.Join(missing, ", "))
	}
	if u, err := url.Parse(cfg.HydraTokenURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("BUILD_CONTROLLER_HYDRA_TOKEN_URL: %q must be an http(s) URL", cfg.HydraTokenURL)
	}
	return cfg, nil
}

// newGitHubTokens dials Application Service's ApplicationPlatformService.
func newGitHubTokens(ctx context.Context, cfg *githubTokensConfig, trust *platformtls.Trust) (build.GitHubTokenMinter, error) {
	client, err := svcauth.DialClient(trust.Context(ctx), cfg.ApplicationPlatformAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		applicationv1.NewApplicationPlatformServiceClient, trust.DialOptions()...)
	if err != nil {
		return nil, fmt.Errorf("dial application platform service: %w", err)
	}
	return build.NewApplicationGitHubTokens(client), nil
}
