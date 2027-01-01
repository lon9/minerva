package main

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/svcauth"
	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
	"github.com/lon9/minerva/services/build"
)

// tagDeleterConfig is what removing a deleted Build's pushed tag needs. The
// Hydra client is the Build Service's trusted ServiceAccount (shared with the
// log archive): registry-admin authorizes the DeleteTag against the
// registry.repositories.tagCleaner role that account holds on the project.
type tagDeleterConfig struct {
	RegistryAdminAddr string
	HydraTokenURL     string
	HydraClientID     string
	HydraClientSecret string
}

// loadTagDeleterConfig reads the tag cleanup settings. An unset
// BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR means disabled (nil): Builds then carry no
// cleanup finalizer for the tag. Once it is set the Hydra client is required, so
// a half-configured controller fails at startup instead of leaking tags.
func loadTagDeleterConfig(getenv func(string) string) (*tagDeleterConfig, error) {
	addr := getenv("BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR")
	if addr == "" {
		return nil, nil
	}
	cfg := &tagDeleterConfig{
		RegistryAdminAddr: addr,
		HydraTokenURL:     getenv("BUILD_CONTROLLER_HYDRA_TOKEN_URL"),
		HydraClientID:     getenv("BUILD_CONTROLLER_HYDRA_CLIENT_ID"),
		HydraClientSecret: getenv("BUILD_CONTROLLER_HYDRA_CLIENT_SECRET"),
	}
	var missing []string
	for key, value := range map[string]string{
		"BUILD_CONTROLLER_HYDRA_TOKEN_URL":     cfg.HydraTokenURL,
		"BUILD_CONTROLLER_HYDRA_CLIENT_ID":     cfg.HydraClientID,
		"BUILD_CONTROLLER_HYDRA_CLIENT_SECRET": cfg.HydraClientSecret,
	} {
		if value == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR is set, so %s is required", strings.Join(missing, ", "))
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return nil, fmt.Errorf("BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR: %q must be host:port: %w", addr, err)
	}
	return cfg, nil
}

func newTagDeleter(ctx context.Context, cfg *tagDeleterConfig, trust *platformtls.Trust) (build.TagDeleter, error) {
	client, err := svcauth.DialClient(trust.Context(ctx), cfg.RegistryAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		registryv1.NewRegistryServiceClient, trust.DialOptions()...)
	if err != nil {
		return nil, fmt.Errorf("dial registry admin: %w", err)
	}
	return build.NewRegistryTagDeleter(client), nil
}
