// Package hydra holds Ory Hydra's server configuration for minerva's IAM
// service and a test that guards its access-token security posture (design
// doc 3, "Gatewayでのアクセストークン検証（ForwardAuth）とaccess token戦略").
package hydra

import (
	"os"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

type hydraConfig struct {
	Strategies struct {
		AccessToken string `yaml:"access_token"`
	} `yaml:"strategies"`
	TTL struct {
		AccessToken  string `yaml:"access_token"`
		RefreshToken string `yaml:"refresh_token"`
	} `yaml:"ttl"`
	OAuth2 struct {
		TokenHook struct {
			URL string `yaml:"url"`
		} `yaml:"token_hook"`
	} `yaml:"oauth2"`
}

func loadHydraConfig(t *testing.T) hydraConfig {
	t.Helper()
	data, err := os.ReadFile("hydra.yml")
	if err != nil {
		t.Fatalf("read hydra.yml: %v", err)
	}
	var cfg hydraConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal hydra.yml: %v", err)
	}
	return cfg
}

// TestHydraConfig_UsesJWTAccessTokenStrategy guards design doc 3's decision
// to use the `jwt` access token strategy rather than `opaque`, which would
// otherwise force the Gateway to call Hydra Admin API's introspect endpoint
// (a closed-off, privileged surface it should never need to reach).
func TestHydraConfig_UsesJWTAccessTokenStrategy(t *testing.T) {
	cfg := loadHydraConfig(t)
	if cfg.Strategies.AccessToken != "jwt" {
		t.Fatalf("strategies.access_token = %q, want %q", cfg.Strategies.AccessToken, "jwt")
	}
}

// TestHydraConfig_ConfiguresTokenHookURL guards design doc 3's requirement
// that IAM Admin's token hook injects principal_type/principal_id into the
// access token, since Hydra's own `sub` claim is not reliably an internal
// Principal id (Client Credentials grants default `sub` to client_id).
func TestHydraConfig_ConfiguresTokenHookURL(t *testing.T) {
	cfg := loadHydraConfig(t)
	if cfg.OAuth2.TokenHook.URL == "" {
		t.Fatal("oauth2.token_hook.url is empty, want IAM Admin's token hook endpoint")
	}
}

// TestHydraConfig_AccessTokenTTLIsShort guards design doc 3's mitigation for
// the "known trade-off: no immediate revocation" of self-contained JWT
// access tokens: TTL must stay within the documented 5-15 minute window so
// the exposure window after a client_secret leak or emergency user
// suspension stays bounded.
func TestHydraConfig_AccessTokenTTLIsShort(t *testing.T) {
	cfg := loadHydraConfig(t)
	ttl, err := time.ParseDuration(cfg.TTL.AccessToken)
	if err != nil {
		t.Fatalf("parse ttl.access_token %q: %v", cfg.TTL.AccessToken, err)
	}
	if ttl < 5*time.Minute || ttl > 15*time.Minute {
		t.Fatalf("ttl.access_token = %s, want between 5m and 15m", ttl)
	}
}

// TestHydraConfig_RefreshTokenTTLIsShorterThanHydraDefault guards design doc
// 3's "両方を意識的に短くする" (access token TTL and refresh token TTL are
// both deliberately shortened, on separate axes): a long-lived refresh
// token would let a stopped user or leaked ServiceAccount credential keep
// minting fresh access tokens well past the access token's own short TTL.
func TestHydraConfig_RefreshTokenTTLIsShorterThanHydraDefault(t *testing.T) {
	cfg := loadHydraConfig(t)
	ttl, err := time.ParseDuration(cfg.TTL.RefreshToken)
	if err != nil {
		t.Fatalf("parse ttl.refresh_token %q: %v", cfg.TTL.RefreshToken, err)
	}
	const hydraDefaultRefreshTokenTTL = 30 * 24 * time.Hour
	if ttl >= hydraDefaultRefreshTokenTTL {
		t.Fatalf("ttl.refresh_token = %s, want shorter than Hydra's default of %s", ttl, hydraDefaultRefreshTokenTTL)
	}
}

// Hydra's login-session cookie must stay host-only (no Domain attribute): the
// tenant apps-domain may share a parent domain with the Console/API, and a
// Domain-scoped cookie would then be readable and overwritable from tenant
// apps (ADR-0080 decision 4).
func TestHydraConfig_CookiesAreHostOnly(t *testing.T) {
	// Arrange
	data, err := os.ReadFile("hydra.yml")
	if err != nil {
		t.Fatalf("read hydra.yml: %v", err)
	}
	var cfg struct {
		Serve struct {
			Cookies map[string]any `yaml:"cookies"`
		} `yaml:"serve"`
	}

	// Act
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("unmarshal hydra.yml: %v", err)
	}

	// Assert
	if domain, ok := cfg.Serve.Cookies["domain"]; ok {
		t.Fatalf("serve.cookies.domain = %v, want unset so cookies are host-only", domain)
	}
}
