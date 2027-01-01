package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func requiredEnv() map[string]string {
	return map[string]string{
		"AI_ADMIN_DATABASE_URL":                "postgres://x",
		"AI_ADMIN_SECRET_ENCRYPTION_KEY_REF":   "k1=env:AI_KEY",
		"AI_ADMIN_HYDRA_TOKEN_URL":             "http://hydra/oauth2/token",
		"AI_ADMIN_HYDRA_CLIENT_ID":             "ai",
		"AI_ADMIN_HYDRA_CLIENT_SECRET":         "s",
		"AI_ADMIN_ORGANIZATION_PLATFORM_ADDR":  "org:8094",
		"AI_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR": "proj:8095",
	}
}

func TestLoadConfig_AppliesDefaultsWhenOnlyRequiredVarsAreSet(t *testing.T) {
	// Act
	cfg, err := loadConfig(envOf(requiredEnv()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, defaultHTTPAddr, cfg.HTTPAddr)
	require.Equal(t, defaultServiceOperatorHTTPAddr, cfg.ServiceOperatorHTTPAddr)
	require.EqualValues(t, defaultDatabaseConns, cfg.DatabaseMaxConns)
	require.Equal(t, defaultShutdownTimeout, cfg.ShutdownTimeout)
	require.False(t, cfg.AllowInsecureEndpoints, "the SSRF exception must default to off")
}

func TestLoadConfig_RejectsEachMissingRequiredVar(t *testing.T) {
	for name := range requiredEnv() {
		t.Run(name, func(t *testing.T) {
			// Arrange
			env := requiredEnv()
			delete(env, name)

			// Act
			_, err := loadConfig(envOf(env))

			// Assert
			require.ErrorContains(t, err, name)
		})
	}
}

func TestLoadConfig_ParsesOverrides(t *testing.T) {
	// Arrange
	env := requiredEnv()
	env["AI_ADMIN_ALLOW_INSECURE_ENDPOINTS"] = "true"
	env["AI_ADMIN_DATABASE_MAX_CONNS"] = "9"
	env["AI_ADMIN_SHUTDOWN_TIMEOUT"] = "45s"

	// Act
	cfg, err := loadConfig(envOf(env))

	// Assert
	require.NoError(t, err)
	require.True(t, cfg.AllowInsecureEndpoints)
	require.EqualValues(t, 9, cfg.DatabaseMaxConns)
	require.Equal(t, 45*time.Second, cfg.ShutdownTimeout)
}

func TestLoadConfig_RejectsMalformedOverrides(t *testing.T) {
	for key, val := range map[string]string{
		"AI_ADMIN_ALLOW_INSECURE_ENDPOINTS": "maybe",
		"AI_ADMIN_DATABASE_MAX_CONNS":       "0",
		"AI_ADMIN_SHUTDOWN_TIMEOUT":         "-1s",
	} {
		t.Run(key, func(t *testing.T) {
			env := requiredEnv()
			env[key] = val

			_, err := loadConfig(envOf(env))

			require.ErrorContains(t, err, key)
		})
	}
}

func TestLoadConfig_AuditDefaultsToOffWithTheAiSourceServiceAndPlatformScope(t *testing.T) {
	// Act
	cfg, err := loadConfig(envOf(requiredEnv()))

	// Assert
	require.NoError(t, err)
	require.Empty(t, cfg.AuditWriterAddr, "audit recording must be opt-in")
	require.Equal(t, "ai", cfg.AuditSourceService)
	require.Equal(t, "00000000-0000-0000-0000-000000000000", cfg.InternalProjectID)
}

func TestLoadConfig_RejectsAnInvalidAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	// Arrange
	off := requiredEnv()
	off["AI_ADMIN_AUDIT_SOURCE_SERVICE"] = "Bad Name"
	on := requiredEnv()
	on["AI_ADMIN_AUDIT_SOURCE_SERVICE"] = "Bad Name"
	on["AI_ADMIN_AUDIT_WRITER_ADDR"] = "audit:9100"

	// Act
	_, errOff := loadConfig(envOf(off))
	_, errOn := loadConfig(envOf(on))

	// Assert
	require.NoError(t, errOff)
	require.ErrorContains(t, errOn, "AI_ADMIN_AUDIT_SOURCE_SERVICE")
}

func TestLoadConfig_GatewayURLIsOptional(t *testing.T) {
	// Arrange
	env := requiredEnv()

	// Act
	without, err := loadConfig(envOf(env))
	require.NoError(t, err)
	env["AI_ADMIN_GATEWAY_URL"] = "gateway:8000"
	env["AI_ADMIN_VALKEY_ADDR"] = "valkey:6379"
	with, err := loadConfig(envOf(env))

	// Assert
	require.NoError(t, err)
	require.Empty(t, without.GatewayURL)
	require.Equal(t, "gateway:8000", with.GatewayURL)
}
