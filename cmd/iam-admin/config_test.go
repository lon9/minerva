package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	vars := map[string]string{
		"IAM_ADMIN_DATABASE_URL":              "postgres://u:p@localhost:5432/iam",
		"IAM_ADMIN_HYDRA_ADMIN_URL":           "http://hydra:4445",
		"IAM_ADMIN_LOGIN_REDIRECT_URL":        "https://iam.minerva.example/iam/login/callback",
		"IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF": "k1=env:IAM_ADMIN_MASTER_KEY",
		"IAM_ADMIN_VALKEY_ADDR":               "localhost:6379",
	}
	for k, v := range vars {
		t.Setenv(k, v)
	}
}

func TestLoadConfig_SucceedsWithAllRequiredVarsSet(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HydraAdminURL != "http://hydra:4445" {
		t.Errorf("HydraAdminURL = %q", cfg.HydraAdminURL)
	}
	if cfg.LoginRedirectURL != "https://iam.minerva.example/iam/login/callback" {
		t.Errorf("LoginRedirectURL = %q", cfg.LoginRedirectURL)
	}
	if cfg.SecretEncryptionKeys != "k1=env:IAM_ADMIN_MASTER_KEY" {
		t.Errorf("SecretEncryptionKeys = %q", cfg.SecretEncryptionKeys)
	}
	if cfg.ValkeyAddr != "localhost:6379" {
		t.Errorf("ValkeyAddr = %q", cfg.ValkeyAddr)
	}
}

func TestLoadConfig_DefaultsHTTPAddrAndKeepsInsecureIdPOff(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HTTPAddr == "" {
		t.Error("HTTPAddr default is empty")
	}
	if cfg.LoginAllowInsecureIdP {
		t.Error("LoginAllowInsecureIdP must default to false (https-only, public-address-only IdPs)")
	}
	if cfg.LoginProvidersJSON != "" {
		t.Errorf("LoginProvidersJSON default = %q, want empty", cfg.LoginProvidersJSON)
	}
}

func TestLoadConfig_FailsFastOnMissingLoginVars(t *testing.T) {
	for _, name := range []string{"IAM_ADMIN_LOGIN_REDIRECT_URL", "IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF"} {
		t.Run(name, func(t *testing.T) {
			setRequiredEnv(t)
			os.Unsetenv(name)

			if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("want an error naming %s, got %v", name, err)
			}
		})
	}
}

func TestLoadConfig_FailsFastOnMissingRequiredVar(t *testing.T) {
	setRequiredEnv(t)
	os.Unsetenv("IAM_ADMIN_HYDRA_ADMIN_URL")

	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected an error for missing IAM_ADMIN_HYDRA_ADMIN_URL, got nil")
	}
}

func TestLoadConfig_FailsFastOnMissingValkeyAddr(t *testing.T) {
	setRequiredEnv(t)
	os.Unsetenv("IAM_ADMIN_VALKEY_ADDR")

	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected an error for missing IAM_ADMIN_VALKEY_ADDR, got nil")
	}
}

func TestLoadConfig_WebConsoleClientDefaultsToDisabled(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	// Mirrors BootstrapOperatorEmail's "empty disables" shape (design doc
	// 10.4): not every deployment boots iam-admin with Hydra already
	// reachable, so registering Web Console's Hydra client must stay opt-in.
	if cfg.WebConsoleClientID != "" {
		t.Errorf("WebConsoleClientID default = %q, want empty (disabled)", cfg.WebConsoleClientID)
	}
}

func TestLoadConfig_ParsesWebConsoleClientSettings(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_WEB_CONSOLE_CLIENT_ID", "web-console")
	t.Setenv("IAM_ADMIN_WEB_CONSOLE_REDIRECT_URLS", "https://console.minerva.example/auth/callback,https://console.minerva.example/auth/callback2")
	t.Setenv("IAM_ADMIN_WEB_CONSOLE_POST_LOGOUT_REDIRECT_URLS", "https://console.minerva.example/")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.WebConsoleClientID != "web-console" {
		t.Errorf("WebConsoleClientID = %q, want %q", cfg.WebConsoleClientID, "web-console")
	}
	wantRedirects := []string{"https://console.minerva.example/auth/callback", "https://console.minerva.example/auth/callback2"}
	if !reflect.DeepEqual(cfg.WebConsoleRedirectURLs, wantRedirects) {
		t.Errorf("WebConsoleRedirectURLs = %v, want %v", cfg.WebConsoleRedirectURLs, wantRedirects)
	}
	wantPostLogout := []string{"https://console.minerva.example/"}
	if !reflect.DeepEqual(cfg.WebConsolePostLogoutRedirectURLs, wantPostLogout) {
		t.Errorf("WebConsolePostLogoutRedirectURLs = %v, want %v", cfg.WebConsolePostLogoutRedirectURLs, wantPostLogout)
	}
}

func TestLoadConfig_CLIClientDefaultsToDisabled(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	// Mirrors WebConsoleClientID's "empty disables" shape: not every
	// deployment boots iam-admin with Hydra already reachable, so
	// registering the CLI's device-flow Hydra client (ADR-0018) must stay
	// opt-in too.
	if cfg.CLIClientID != "" {
		t.Errorf("CLIClientID default = %q, want empty (disabled)", cfg.CLIClientID)
	}
}

func TestLoadConfig_ParsesCLIClientSetting(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_CLI_CLIENT_ID", "minerva-cli")
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.CLIClientID != "minerva-cli" {
		t.Errorf("CLIClientID = %q, want %q", cfg.CLIClientID, "minerva-cli")
	}
	if cfg.HydraPublicURL != "http://hydra:4444" {
		t.Errorf("HydraPublicURL = %q, want %q", cfg.HydraPublicURL, "http://hydra:4444")
	}
}

func TestLoadConfig_DefaultsAuthzNodeAgentSocketPathAndFallbackAddr(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	// Mirrors cmd/iam-nodeagent's own defaultSocketPath (.env.example: "pkg/
	// authz.Dial callers should point at IAM_NODEAGENT_SOCKET_PATH") so a
	// caller with no override reaches the same local dev Node Agent.
	if cfg.AuthzNodeAgentSocketPath != "/tmp/minerva-iam-authz.sock" {
		t.Errorf("AuthzNodeAgentSocketPath default = %q, want /tmp/minerva-iam-authz.sock", cfg.AuthzNodeAgentSocketPath)
	}
	if cfg.AuthzFallbackAddr != "localhost:9095" {
		t.Errorf("AuthzFallbackAddr default = %q, want localhost:9095", cfg.AuthzFallbackAddr)
	}
}

func TestLoadConfig_ParsesAuthzNodeAgentSocketPathAndFallbackAddrOverrides(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_NODEAGENT_SOCKET_PATH", "/var/run/minerva/authz.sock")
	t.Setenv("IAM_ADMIN_AUTHZ_FALLBACK_ADDR", "iam-authz.internal:9090")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.AuthzNodeAgentSocketPath != "/var/run/minerva/authz.sock" {
		t.Errorf("AuthzNodeAgentSocketPath = %q, want /var/run/minerva/authz.sock", cfg.AuthzNodeAgentSocketPath)
	}
	if cfg.AuthzFallbackAddr != "iam-authz.internal:9090" {
		t.Errorf("AuthzFallbackAddr = %q, want iam-authz.internal:9090", cfg.AuthzFallbackAddr)
	}
}

func TestLoadConfig_DefaultsPlatformHTTPAddr(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	// IamPlatformAdminService (ADR-0022) is served on its own listener, on a
	// different default port than HTTPAddr's :8081 - the two must never
	// collide when both are left at their defaults.
	if cfg.PlatformHTTPAddr == "" || cfg.PlatformHTTPAddr == cfg.HTTPAddr {
		t.Errorf("PlatformHTTPAddr default = %q (HTTPAddr = %q), want a non-empty value distinct from HTTPAddr", cfg.PlatformHTTPAddr, cfg.HTTPAddr)
	}
}

func TestLoadConfig_ParsesPlatformHTTPAddrOverride(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_PLATFORM_HTTP_ADDR", ":9091")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.PlatformHTTPAddr != ":9091" {
		t.Errorf("PlatformHTTPAddr = %q, want :9091", cfg.PlatformHTTPAddr)
	}
}

func TestLoadConfig_FailsFastWhenCLIClientSetWithoutHydraPublicURL(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_CLI_CLIENT_ID", "minerva-cli")

	if _, err := loadConfig(); err == nil {
		t.Fatal("expected an error when IAM_ADMIN_CLI_CLIENT_ID is set without IAM_ADMIN_HYDRA_PUBLIC_URL, got nil")
	}
}

// TestLoadConfig_DefaultsConnectionPoolSizes guards the 2026-09-09
// resource-minimization decision to stop relying on pgxpool's own library
// default (which scales with GOMAXPROCS rather than IAM Admin's actual,
// low-frequency management-operation load, ADR-0005) and instead declare an
// explicit, tuned ceiling. ValkeyPipelineMultiplex's default is 0 (ADR-0032)
// - unlike go-redis's PoolSize, 0 is the intentional low-resource default,
// not an unset/invalid sentinel.
func TestLoadConfig_DefaultsConnectionPoolSizes(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.DatabaseMaxConns <= 0 {
		t.Errorf("DatabaseMaxConns = %d, want > 0", cfg.DatabaseMaxConns)
	}
	if cfg.ValkeyPipelineMultiplex != 0 {
		t.Errorf("ValkeyPipelineMultiplex = %d, want 0", cfg.ValkeyPipelineMultiplex)
	}
}

func TestLoadConfig_OverridesConnectionPoolSizesFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_DATABASE_MAX_CONNS", "7")
	t.Setenv("IAM_ADMIN_VALKEY_PIPELINE_MULTIPLEX", "3")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.DatabaseMaxConns != 7 {
		t.Errorf("DatabaseMaxConns = %d, want 7", cfg.DatabaseMaxConns)
	}
	if cfg.ValkeyPipelineMultiplex != 3 {
		t.Errorf("ValkeyPipelineMultiplex = %d, want 3", cfg.ValkeyPipelineMultiplex)
	}
}

// TestLoadConfig_HydraClientDefaultsToDisabled guards
// dialServiceOperator's own outbound auth (ADR-0029's ServiceOperatorService
// now crossing deploy/helm/traefik/dynamic's ForwardAuth chain): mirrors CLIClientID's
// "empty disables" shape, since not every deployment needs
// InitializeServiceCatalog wired up immediately.
func TestLoadConfig_HydraClientDefaultsToDisabled(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HydraClientID != "" {
		t.Errorf("HydraClientID default = %q, want empty (disabled)", cfg.HydraClientID)
	}
}

func TestLoadConfig_ParsesHydraClientSetting(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin-service-account")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "shh")
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HydraClientID != "iam-admin-service-account" {
		t.Errorf("HydraClientID = %q, want %q", cfg.HydraClientID, "iam-admin-service-account")
	}
	if cfg.HydraClientSecret != "shh" {
		t.Errorf("HydraClientSecret = %q, want %q", cfg.HydraClientSecret, "shh")
	}
}

// TestLoadConfig_FailsFastWhenHydraClientSetWithoutHydraClientSecret guards
// against a half-configured ServiceAccount identity silently authenticating
// with an empty secret rather than failing at boot.
func TestLoadConfig_FailsFastWhenHydraClientSetWithoutHydraClientSecret(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin-service-account")
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")

	if _, err := loadConfig(); err == nil {
		t.Fatal("expected an error when IAM_ADMIN_HYDRA_CLIENT_ID is set without IAM_ADMIN_HYDRA_CLIENT_SECRET, got nil")
	}
}

// TestLoadConfig_FailsFastWhenHydraClientSetWithoutHydraPublicURL guards
// dialServiceOperator's token-URL derivation (HydraPublicURL +
// "/oauth2/token", mirroring the device bridge's identical derivation) -
// without it there is no token endpoint to authenticate against.
func TestLoadConfig_FailsFastWhenHydraClientSetWithoutHydraPublicURL(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin-service-account")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "shh")

	if _, err := loadConfig(); err == nil {
		t.Fatal("expected an error when IAM_ADMIN_HYDRA_CLIENT_ID is set without IAM_ADMIN_HYDRA_PUBLIC_URL, got nil")
	}
}

func TestLoadConfig_FailsFastOnInvalidConnectionPoolSizes(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{"non-numeric max conns", map[string]string{"IAM_ADMIN_DATABASE_MAX_CONNS": "not-a-number"}},
		{"zero max conns", map[string]string{"IAM_ADMIN_DATABASE_MAX_CONNS": "0"}},
		{"non-numeric pipeline multiplex", map[string]string{"IAM_ADMIN_VALKEY_PIPELINE_MULTIPLEX": "not-a-number"}},
		{"negative pipeline multiplex", map[string]string{"IAM_ADMIN_VALKEY_PIPELINE_MULTIPLEX": "-1"}},
		{"out-of-range pipeline multiplex", map[string]string{"IAM_ADMIN_VALKEY_PIPELINE_MULTIPLEX": "9"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			if _, err := loadConfig(); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestLoadConfig_DefaultsShutdownTimeout(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ShutdownTimeout != defaultShutdownTimeout {
		t.Errorf("ShutdownTimeout = %v, want %v", cfg.ShutdownTimeout, defaultShutdownTimeout)
	}
}

func TestLoadConfig_ParsesShutdownTimeoutOverride(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_SHUTDOWN_TIMEOUT", "3s")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 3s", cfg.ShutdownTimeout)
	}
}

func TestLoadConfig_FailsFastOnInvalidShutdownTimeout(t *testing.T) {
	for name, value := range map[string]string{
		"not a duration": "later",
		"zero":           "0s",
		"negative":       "-5s",
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			setRequiredEnv(t)
			t.Setenv("IAM_ADMIN_SHUTDOWN_TIMEOUT", value)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatalf("expected an error for IAM_ADMIN_SHUTDOWN_TIMEOUT=%q, got nil", value)
			}
		})
	}
}

func TestLoadConfig_AuditDefaultsToOff(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.AuditWriterAddr != "" {
		t.Errorf("AuditWriterAddr = %q, want empty (audit off)", cfg.AuditWriterAddr)
	}
	if cfg.AuditSourceService != "iam" {
		t.Errorf("AuditSourceService = %q, want the default %q (the service_name IAM registers its catalog under)", cfg.AuditSourceService, "iam")
	}
}

func TestLoadConfig_ParsesAuditSettings(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_AUDIT_WRITER_ADDR", "audit-writer:9096")
	t.Setenv("IAM_ADMIN_AUDIT_SOURCE_SERVICE", "iam-admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.AuditWriterAddr != "audit-writer:9096" || cfg.AuditSourceService != "iam-admin" {
		t.Errorf("audit config = %q/%q, want audit-writer:9096/iam-admin", cfg.AuditWriterAddr, cfg.AuditSourceService)
	}
}

func TestLoadConfig_FailsFastOnAnInvalidAuditSourceServiceWhenAuditIsOn(t *testing.T) {
	// Arrange: the writer refuses any other name and the sender resends refused
	// batches, so a bad name would surface only as a growing queue.
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_AUDIT_WRITER_ADDR", "audit-writer:9096")
	t.Setenv("IAM_ADMIN_AUDIT_SOURCE_SERVICE", "IAM Admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil {
		t.Fatal("loadConfig returned nil error, want an invalid IAM_ADMIN_AUDIT_SOURCE_SERVICE refused")
	}
}

func TestLoadConfig_IgnoresAStrayAuditSourceServiceWhenAuditIsOff(t *testing.T) {
	// Arrange: a leftover value must not stop a deployment that does not use audit.
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_AUDIT_SOURCE_SERVICE", "IAM Admin")

	// Act
	_, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
}

func TestLoadConfig_FailsFastWhenAuditIsOnWithoutTheHydraClient(t *testing.T) {
	// Arrange: the ingest token is fetched with IAM Admin's own Hydra client, so
	// without it every send would fail after startup instead of at it.
	tests := []struct {
		name   string
		unset  string
		wantIn string
	}{
		{"client id", "IAM_ADMIN_HYDRA_CLIENT_ID", "IAM_ADMIN_HYDRA_CLIENT_ID"},
		{"client secret", "IAM_ADMIN_HYDRA_CLIENT_SECRET", "IAM_ADMIN_HYDRA_CLIENT_SECRET"},
		{"public url", "IAM_ADMIN_HYDRA_PUBLIC_URL", "IAM_ADMIN_HYDRA_PUBLIC_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("IAM_ADMIN_AUDIT_WRITER_ADDR", "audit-writer:9096")
			t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
			t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
			t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")
			t.Setenv(tt.unset, "")

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatal("loadConfig returned nil error, want the missing var reported")
			}
			if !strings.Contains(err.Error(), tt.wantIn) {
				t.Errorf("error = %q, want it to name %s", err, tt.wantIn)
			}
		})
	}
}

func TestLoadConfig_OrganizationPlatformAdminDefaultsToOff(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.OrganizationPlatformAdminAddr != "" {
		t.Errorf("OrganizationPlatformAdminAddr = %q, want empty (bootstrap platform-organization-membership grant off)", cfg.OrganizationPlatformAdminAddr)
	}
}

func TestLoadConfig_ParsesOrganizationPlatformAdminAddr(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR", "organization-admin:8094")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.OrganizationPlatformAdminAddr != "organization-admin:8094" {
		t.Errorf("OrganizationPlatformAdminAddr = %q, want organization-admin:8094", cfg.OrganizationPlatformAdminAddr)
	}
}

func TestLoadConfig_FailsFastWhenOrganizationPlatformAdminAddrIsSetWithoutTheHydraClient(t *testing.T) {
	// Arrange: the grant call is authenticated with IAM Admin's own Hydra
	// client (mirrors Audit/Notification's identical gate above), so without
	// it every bootstrap-operator login's grant attempt would fail after
	// startup instead of at it.
	tests := []struct {
		name   string
		unset  string
		wantIn string
	}{
		{"client id", "IAM_ADMIN_HYDRA_CLIENT_ID", "IAM_ADMIN_HYDRA_CLIENT_ID"},
		{"client secret", "IAM_ADMIN_HYDRA_CLIENT_SECRET", "IAM_ADMIN_HYDRA_CLIENT_SECRET"},
		{"public url", "IAM_ADMIN_HYDRA_PUBLIC_URL", "IAM_ADMIN_HYDRA_PUBLIC_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("IAM_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR", "organization-admin:8094")
			t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
			t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
			t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")
			t.Setenv(tt.unset, "")

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatal("loadConfig returned nil error, want the missing var reported")
			}
			if !strings.Contains(err.Error(), tt.wantIn) {
				t.Errorf("error = %q, want it to name %s", err, tt.wantIn)
			}
		})
	}
}

func TestLoadConfig_IgnoresAStrayOrganizationPlatformAdminAddrHydraGapWhenAddrIsOff(t *testing.T) {
	// Arrange: a leftover value must not stop a deployment that does not use
	// this grant.
	setRequiredEnv(t)

	// Act
	_, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
}

// setApplicationPlatformEnv sets everything the WorkloadIdentityBinding RPCs
// need: workload identity itself (for the Hydra trust they register), the
// Hydra client that authenticates the ownership check, and the address.
func setApplicationPlatformEnv(t *testing.T) {
	t.Helper()
	setRequiredEnv(t)
	for k, v := range map[string]string{
		"IAM_ADMIN_APPLICATION_PLATFORM_ADDR":               "application-admin:8097",
		"IAM_ADMIN_HYDRA_CLIENT_ID":                         "iam-admin",
		"IAM_ADMIN_HYDRA_CLIENT_SECRET":                     "s3cret",
		"IAM_ADMIN_HYDRA_PUBLIC_URL":                        "http://hydra:4444",
		"IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR": "project-admin:8098",
		"IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_ID":             "wi-exchanger",
		"IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_SECRET":         "wi-secret",
	} {
		t.Setenv(k, v)
	}
}

func TestLoadConfig_ApplicationPlatformDefaultsToOff(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ApplicationPlatformAddr != "" {
		t.Errorf("ApplicationPlatformAddr = %q, want empty (WorkloadIdentityBinding RPCs off)", cfg.ApplicationPlatformAddr)
	}
}

func TestLoadConfig_ParsesApplicationPlatformAddr(t *testing.T) {
	// Arrange
	setApplicationPlatformEnv(t)

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ApplicationPlatformAddr != "application-admin:8097" {
		t.Errorf("ApplicationPlatformAddr = %q, want application-admin:8097", cfg.ApplicationPlatformAddr)
	}
}

func TestLoadConfig_FailsFastWhenApplicationPlatformAddrIsSetWithoutItsPrerequisites(t *testing.T) {
	// Arrange: without workload identity there is no Hydra trust to register,
	// and without the Hydra client the ownership check cannot authenticate, so
	// every create would fail after startup rather than at it.
	for _, missing := range []string{
		"IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR",
		"IAM_ADMIN_HYDRA_CLIENT_ID",
		"IAM_ADMIN_HYDRA_CLIENT_SECRET",
		"IAM_ADMIN_HYDRA_PUBLIC_URL",
	} {
		t.Run(missing, func(t *testing.T) {
			setApplicationPlatformEnv(t)
			t.Setenv(missing, "")

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatal("loadConfig returned nil error, want the missing var reported")
			}
			if !strings.Contains(err.Error(), missing) {
				t.Errorf("error = %q, want it to name %s", err, missing)
			}
		})
	}
}

func TestLoadConfig_ParsesFunctionPlatformAddr(t *testing.T) {
	// Arrange
	setApplicationPlatformEnv(t)
	t.Setenv("IAM_ADMIN_FUNCTION_PLATFORM_ADDR", "function-admin:8099")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.FunctionPlatformAddr != "function-admin:8099" {
		t.Errorf("FunctionPlatformAddr = %q, want function-admin:8099", cfg.FunctionPlatformAddr)
	}
}

func TestLoadConfig_FailsFastWhenFunctionPlatformAddrIsSetWithoutApplicationPlatformAddr(t *testing.T) {
	// Arrange: the function binding path lives behind the same RPCs, so a
	// Function address alone would silently leave them Unimplemented.
	setApplicationPlatformEnv(t)
	t.Setenv("IAM_ADMIN_APPLICATION_PLATFORM_ADDR", "")
	t.Setenv("IAM_ADMIN_FUNCTION_PLATFORM_ADDR", "function-admin:8099")

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil {
		t.Fatal("loadConfig returned nil error, want IAM_ADMIN_FUNCTION_PLATFORM_ADDR rejected")
	}
	if !strings.Contains(err.Error(), "IAM_ADMIN_FUNCTION_PLATFORM_ADDR") {
		t.Errorf("error = %q, want it to name IAM_ADMIN_FUNCTION_PLATFORM_ADDR", err)
	}
}

func TestLoadConfig_NotificationsDefaultToOff(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NotificationWorkerAddr != "" {
		t.Errorf("NotificationWorkerAddr = %q, want empty (notifications off)", cfg.NotificationWorkerAddr)
	}
	if cfg.NotificationSourceService != "iam" {
		t.Errorf("NotificationSourceService = %q, want the default %q (the service_name IAM registers its catalog under)", cfg.NotificationSourceService, "iam")
	}
}

func TestLoadConfig_ParsesNotificationSettings(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_NOTIFICATION_WORKER_ADDR", "notification-worker:9097")
	t.Setenv("IAM_ADMIN_NOTIFICATION_SOURCE_SERVICE", "iam-admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NotificationWorkerAddr != "notification-worker:9097" || cfg.NotificationSourceService != "iam-admin" {
		t.Errorf("notification config = %q/%q, want notification-worker:9097/iam-admin", cfg.NotificationWorkerAddr, cfg.NotificationSourceService)
	}
}

func TestLoadConfig_FailsFastOnAnInvalidNotificationSourceServiceWhenNotificationsAreOn(t *testing.T) {
	// Arrange: the worker refuses any other name and the sender resends refused
	// batches, so a bad name would surface only as a growing queue.
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_NOTIFICATION_WORKER_ADDR", "notification-worker:9097")
	t.Setenv("IAM_ADMIN_NOTIFICATION_SOURCE_SERVICE", "IAM Admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil {
		t.Fatal("loadConfig returned nil error, want an invalid IAM_ADMIN_NOTIFICATION_SOURCE_SERVICE refused")
	}
}

func TestLoadConfig_IgnoresAStrayNotificationSourceServiceWhenNotificationsAreOff(t *testing.T) {
	// Arrange: a leftover value must not stop a deployment that does not use
	// notifications.
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_NOTIFICATION_SOURCE_SERVICE", "IAM Admin")

	// Act
	_, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
}

func TestLoadConfig_FailsFastWhenNotificationsAreOnWithoutTheHydraClient(t *testing.T) {
	// Arrange: the ingest token is fetched with IAM Admin's own Hydra client, so
	// without it every send would fail after startup instead of at it.
	tests := []struct {
		name   string
		unset  string
		wantIn string
	}{
		{"client id", "IAM_ADMIN_HYDRA_CLIENT_ID", "IAM_ADMIN_HYDRA_CLIENT_ID"},
		{"client secret", "IAM_ADMIN_HYDRA_CLIENT_SECRET", "IAM_ADMIN_HYDRA_CLIENT_SECRET"},
		{"public url", "IAM_ADMIN_HYDRA_PUBLIC_URL", "IAM_ADMIN_HYDRA_PUBLIC_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("IAM_ADMIN_NOTIFICATION_WORKER_ADDR", "notification-worker:9097")
			t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
			t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
			t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")
			t.Setenv(tt.unset, "")

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatal("loadConfig returned nil error, want the missing var reported")
			}
			if !strings.Contains(err.Error(), tt.wantIn) {
				t.Errorf("error = %q, want it to name %s", err, tt.wantIn)
			}
		})
	}
}

func setWorkloadIdentityEnv(t *testing.T) {
	t.Helper()
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_HYDRA_PUBLIC_URL", "http://hydra:4444")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_ID", "iam-admin")
	t.Setenv("IAM_ADMIN_HYDRA_CLIENT_SECRET", "s3cret")
	t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_PROJECT_PLATFORM_ADDR", "project-admin:8098")
	t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_ID", "workload-identity-exchanger")
	t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_SECRET", "shh")
}

func TestLoadConfig_WorkloadIdentityDefaultsToDisabled(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.WorkloadIdentity.Enabled() {
		t.Errorf("WorkloadIdentity.Enabled() = true by default, want false")
	}
}

func TestLoadConfig_ParsesWorkloadIdentitySettings(t *testing.T) {
	setWorkloadIdentityEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := workloadIdentityConfig{
		ProjectPlatformAddr: "project-admin:8098",
		// Derived from IAM_ADMIN_HYDRA_PUBLIC_URL: Hydra's jwt-bearer grant requires
		// the assertion's aud to be its own token URL (RFC 7523), and a projected
		// token carries a single aud, so this is also what binds and what Pods get.
		Audience:     "http://hydra:4444/oauth2/token",
		ClientID:     "workload-identity-exchanger",
		ClientSecret: "shh",

		TrustSyncInterval: 5 * time.Minute,
	}
	if cfg.WorkloadIdentity != want {
		t.Errorf("WorkloadIdentity = %+v, want %+v", cfg.WorkloadIdentity, want)
	}
	if !cfg.WorkloadIdentity.Enabled() {
		t.Error("WorkloadIdentity.Enabled() = false, want true")
	}
}

// TestLoadConfig_FailsFastWhenWorkloadIdentityIsHalfConfigured guards against
// an exchange endpoint that boots with an empty client secret:
// it is reachable without a Bearer token, so a missing value must stop boot.
func TestLoadConfig_FailsFastWhenWorkloadIdentityIsHalfConfigured(t *testing.T) {
	for _, missing := range []string{
		"IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_ID",
		"IAM_ADMIN_WORKLOAD_IDENTITY_CLIENT_SECRET",
		"IAM_ADMIN_HYDRA_PUBLIC_URL",
		"IAM_ADMIN_HYDRA_CLIENT_ID",
		"IAM_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		t.Run(missing, func(t *testing.T) {
			setWorkloadIdentityEnv(t)
			t.Setenv(missing, "")

			_, err := loadConfig()
			if err == nil {
				t.Fatalf("expected an error when %s is unset, got nil", missing)
			}
			if !strings.Contains(err.Error(), missing) {
				t.Errorf("error %q does not name %s", err, missing)
			}
		})
	}
}

func TestLoadConfig_WorkloadIdentityTrustSyncIntervalDefaultsToFiveMinutes(t *testing.T) {
	setWorkloadIdentityEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	if cfg.WorkloadIdentity.TrustSyncInterval != 5*time.Minute {
		t.Errorf("TrustSyncInterval = %v, want 5m", cfg.WorkloadIdentity.TrustSyncInterval)
	}
}

func TestLoadConfig_ParsesWorkloadIdentityTrustSyncInterval(t *testing.T) {
	setWorkloadIdentityEnv(t)
	t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_TRUST_SYNC_INTERVAL", "30s")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	if cfg.WorkloadIdentity.TrustSyncInterval != 30*time.Second {
		t.Errorf("TrustSyncInterval = %v, want 30s", cfg.WorkloadIdentity.TrustSyncInterval)
	}
}

func TestLoadConfig_RejectsInvalidWorkloadIdentityTrustSyncInterval(t *testing.T) {
	for _, v := range []string{"abc", "0s", "-1m"} {
		setWorkloadIdentityEnv(t)
		t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_TRUST_SYNC_INTERVAL", v)

		if _, err := loadConfig(); err == nil {
			t.Errorf("loadConfig with interval %q succeeded, want error", v)
		}
	}
}

func TestLoadConfig_ParsesHydraBrowserURL(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_HYDRA_BROWSER_URL", "http://localhost:4444")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HydraBrowserURL != "http://localhost:4444" {
		t.Errorf("HydraBrowserURL = %q, want %q", cfg.HydraBrowserURL, "http://localhost:4444")
	}
}

// Browsers and CLIs must get an address they can reach, which differs from the
// in-cluster HydraPublicURL whenever Hydra is reached from outside another way.
func TestHydraBrowserURL_PrefersTheBrowserAddress(t *testing.T) {
	cases := map[string]struct {
		cfg  config
		want string
	}{
		"falls back to the public URL": {cfg: config{HydraPublicURL: "http://hydra:4444"}, want: "http://hydra:4444"},
		"prefers the browser URL":      {cfg: config{HydraPublicURL: "http://hydra:4444", HydraBrowserURL: "http://localhost:4444"}, want: "http://localhost:4444"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := hydraBrowserURL(tc.cfg); got != tc.want {
				t.Fatalf("hydraBrowserURL = %q, want %q", got, tc.want)
			}
		})
	}
}

// Hydra's jwt-bearer grant wants the assertion's aud to be Hydra's *own* public
// token URL (urls.self.public). Where iam-admin reaches Hydra by another name
// (the Kind stack: in-cluster Service vs. the browser-facing localhost), the
// derived value would never match, so it can be set explicitly.
func TestLoadConfig_WorkloadIdentityAudienceCanBeOverridden(t *testing.T) {
	setWorkloadIdentityEnv(t)
	t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_AUDIENCE", "http://localhost:4444/oauth2/token")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if got, want := cfg.WorkloadIdentity.Audience, "http://localhost:4444/oauth2/token"; got != want {
		t.Errorf("Audience = %q, want the override %q", got, want)
	}
}

// The pull audience is the aud kubelet credential providers request for image
// pulls (ADR-0132). It is a different value from the exchange audience so a
// pull token can never be exchanged, and leaving it unset keeps
// ResolveProjectAgent off.
func TestLoadConfig_WorkloadIdentityPullAudienceIsOptional(t *testing.T) {
	setWorkloadIdentityEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.WorkloadIdentity.PullAudience != "" {
		t.Errorf("PullAudience = %q, want empty by default", cfg.WorkloadIdentity.PullAudience)
	}

	t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_PULL_AUDIENCE", "minerva-registry-pull")
	cfg, err = loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if got, want := cfg.WorkloadIdentity.PullAudience, "minerva-registry-pull"; got != want {
		t.Errorf("PullAudience = %q, want %q", got, want)
	}
}

func TestLoadConfig_WorkloadIdentityPullAudienceMustDifferFromTheExchangeAudience(t *testing.T) {
	setWorkloadIdentityEnv(t)
	t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_AUDIENCE", "http://localhost:4444/oauth2/token")
	t.Setenv("IAM_ADMIN_WORKLOAD_IDENTITY_PULL_AUDIENCE", "http://localhost:4444/oauth2/token")

	if _, err := loadConfig(); err == nil {
		t.Fatal("loadConfig accepted a pull audience equal to the exchange audience")
	}
}

func TestLoadConfig_BootstrapOperatorEmailRequiresProvider(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL", "operator@example.com")
	os.Unsetenv("IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER")

	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER") {
		t.Fatalf("want an error naming IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER, got %v", err)
	}

	t.Setenv("IAM_ADMIN_BOOTSTRAP_OPERATOR_PROVIDER", "google")
	if _, err := loadConfig(); err != nil {
		t.Fatalf("loadConfig with provider set: %v", err)
	}
}

func TestLoadConfig_ClusterJWKSPlainHTTPIsOffUnlessSet(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	off, offErr := loadConfig()
	t.Setenv("IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP", "true")
	on, onErr := loadConfig()
	t.Setenv("IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP", "yes please")
	_, badErr := loadConfig()

	// Assert
	if offErr != nil || onErr != nil {
		t.Fatalf("loadConfig: %v / %v", offErr, onErr)
	}
	if off.WorkloadIdentity.ClusterJWKSAllowHTTP {
		t.Error("plain-HTTP cluster JWKS must be off by default")
	}
	if !on.WorkloadIdentity.ClusterJWKSAllowHTTP {
		t.Error("IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP=true must enable it")
	}
	if badErr == nil {
		t.Error("an unparsable IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP must fail fast")
	}
}
