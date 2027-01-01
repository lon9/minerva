package main

import (
	"maps"
	"strings"
	"testing"
	"time"
)

const testDatabaseURL = "postgres://notification:notification@localhost:5432/notification?sslmode=disable"

const testListenDatabaseURL = "postgres://notification:notification@postgres-rw:5432/notification?sslmode=disable"

// setEnv sets notification-admin's env vars for one test, clearing everything
// else the config reads so the host environment cannot leak in.
func setEnv(t *testing.T, overrides map[string]string) {
	t.Helper()
	base := map[string]string{
		"NOTIFICATION_ADMIN_DATABASE_URL":                "",
		"NOTIFICATION_ADMIN_DATABASE_MAX_CONNS":          "",
		"NOTIFICATION_ADMIN_LISTEN_DATABASE_URL":         "",
		"NOTIFICATION_ADMIN_HTTP_ADDR":                   "",
		"NOTIFICATION_ADMIN_PLATFORM_HTTP_ADDR":          "",
		"NOTIFICATION_ADMIN_SHUTDOWN_TIMEOUT":            "",
		"NOTIFICATION_ADMIN_AUTHZ_FALLBACK_ADDR":         "",
		"IAM_NODEAGENT_SOCKET_PATH":                      "",
		"NOTIFICATION_ADMIN_WORKER_ADDR":                 "",
		"NOTIFICATION_ADMIN_NOTIFICATION_SOURCE_SERVICE": "",
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":             "",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":             "",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET":         "",
		"NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF":   "",
		"NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR":           "",
		"NOTIFICATION_ADMIN_AUDIT_SOURCE_SERVICE":        "",
	}
	maps.Copy(base, overrides)
	for k, v := range base {
		t.Setenv(k, v)
	}
}

func TestLoadConfigAppliesDefaults(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"NOTIFICATION_ADMIN_DATABASE_URL":        testDatabaseURL,
		"NOTIFICATION_ADMIN_WORKER_ADDR":         "notification-worker:9097",
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":     "https://hydra.internal/oauth2/token",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":     "notification-client",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET": "notification-secret",
	})

	// Act
	cfg, err := loadConfig()

	// Assert: the authz defaults match cmd/iam-admin, cmd/project-admin and
	// cmd/audit-admin, so every pkg/authz.Dial caller on a node reaches the
	// same Node Agent.
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := config{
		DatabaseURL:      testDatabaseURL,
		DatabaseMaxConns: 5,
		HTTPAddr:         ":8089",
		PlatformHTTPAddr: ":8091",
		// 20s drain + 5s observability flush must fit Kubernetes' default 30s
		// terminationGracePeriodSeconds.
		ShutdownTimeout:           20 * time.Second,
		AuthzNodeAgentSocketPath:  "/tmp/minerva-iam-authz.sock",
		AuthzFallbackAddr:         "localhost:9095",
		NotificationWorkerAddr:    "notification-worker:9097",
		NotificationSourceService: "notification",
		HydraTokenURL:             "https://hydra.internal/oauth2/token",
		HydraClientID:             "notification-client",
		HydraClientSecret:         "notification-secret",
		AuditSourceService:        "notification",
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigReadsOverrides(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"NOTIFICATION_ADMIN_DATABASE_URL":                testDatabaseURL,
		"NOTIFICATION_ADMIN_DATABASE_MAX_CONNS":          "9",
		"NOTIFICATION_ADMIN_LISTEN_DATABASE_URL":         testListenDatabaseURL,
		"NOTIFICATION_ADMIN_HTTP_ADDR":                   ":18089",
		"NOTIFICATION_ADMIN_PLATFORM_HTTP_ADDR":          ":18091",
		"NOTIFICATION_ADMIN_SHUTDOWN_TIMEOUT":            "10s",
		"NOTIFICATION_ADMIN_AUTHZ_FALLBACK_ADDR":         "iam-authz:9095",
		"IAM_NODEAGENT_SOCKET_PATH":                      "/run/minerva/authz.sock",
		"NOTIFICATION_ADMIN_WORKER_ADDR":                 "notification-worker:19097",
		"NOTIFICATION_ADMIN_NOTIFICATION_SOURCE_SERVICE": "notification-staging",
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":             "https://hydra.internal/oauth2/token",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":             "notification-client",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET":         "notification-secret",
	})

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := config{
		DatabaseURL:               testDatabaseURL,
		DatabaseMaxConns:          9,
		ListenDatabaseURL:         testListenDatabaseURL,
		HTTPAddr:                  ":18089",
		PlatformHTTPAddr:          ":18091",
		ShutdownTimeout:           10 * time.Second,
		AuthzNodeAgentSocketPath:  "/run/minerva/authz.sock",
		AuthzFallbackAddr:         "iam-authz:9095",
		NotificationWorkerAddr:    "notification-worker:19097",
		NotificationSourceService: "notification-staging",
		HydraTokenURL:             "https://hydra.internal/oauth2/token",
		HydraClientID:             "notification-client",
		HydraClientSecret:         "notification-secret",
		AuditSourceService:        "notification",
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigRequiresDatabaseURL(t *testing.T) {
	// Arrange
	setEnv(t, nil)

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_ADMIN_DATABASE_URL") {
		t.Fatalf("err = %v, want it to name NOTIFICATION_ADMIN_DATABASE_URL", err)
	}
}

func TestLoadConfigRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		env   string
		value string
	}{
		{"max conns zero", "NOTIFICATION_ADMIN_DATABASE_MAX_CONNS", "0"},
		{"max conns not a number", "NOTIFICATION_ADMIN_DATABASE_MAX_CONNS", "many"},
		{"shutdown timeout not a duration", "NOTIFICATION_ADMIN_SHUTDOWN_TIMEOUT", "later"},
		{"shutdown timeout zero", "NOTIFICATION_ADMIN_SHUTDOWN_TIMEOUT", "0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			setEnv(t, map[string]string{
				"NOTIFICATION_ADMIN_DATABASE_URL":        testDatabaseURL,
				"NOTIFICATION_ADMIN_WORKER_ADDR":         "notification-worker:9097",
				"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":     "https://hydra.internal/oauth2/token",
				"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":     "notification-client",
				"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET": "notification-secret",
				tt.env:                                   tt.value,
			})

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), tt.env) {
				t.Fatalf("err = %v, want it to name %s", err, tt.env)
			}
		})
	}
}

func TestLoadConfigErrorsNeverEchoCredentials(t *testing.T) {
	// Arrange: an invalid value alongside a URL carrying a password.
	setEnv(t, map[string]string{
		"NOTIFICATION_ADMIN_DATABASE_URL":        "postgres://notification:pgs3cret@localhost:5432/notification",
		"NOTIFICATION_ADMIN_DATABASE_MAX_CONNS":  "0",
		"NOTIFICATION_ADMIN_WORKER_ADDR":         "notification-worker:9097",
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":     "https://hydra.internal/oauth2/token",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":     "notification-client",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET": "notification-secret",
	})

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil {
		t.Fatal("loadConfig succeeded with an invalid value")
	}
	if strings.Contains(err.Error(), "pgs3cret") {
		t.Fatalf("error leaks a credential: %v", err)
	}
}

func destinationEnv(extra map[string]string) map[string]string {
	env := map[string]string{
		"NOTIFICATION_ADMIN_DATABASE_URL":        testDatabaseURL,
		"NOTIFICATION_ADMIN_WORKER_ADDR":         "notification-worker:9097",
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":     "https://hydra.internal/oauth2/token",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":     "notification-client",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET": "notification-secret",
	}
	maps.Copy(env, extra)
	return env
}

func TestLoadConfigDestinationsAndAuditAreOffByDefault(t *testing.T) {
	// Arrange
	setEnv(t, destinationEnv(nil))

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SecretEncryptionKeys != "" || cfg.AuditWriterAddr != "" || cfg.AuditSourceService != "notification" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadConfigReadsTheDestinationKeysAndAudit(t *testing.T) {
	// Arrange
	setEnv(t, destinationEnv(map[string]string{
		"NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF": "k1=env:NOTIFICATION_KEY",
		"NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR":         "audit-writer:9098",
	}))

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SecretEncryptionKeys != "k1=env:NOTIFICATION_KEY" || cfg.AuditWriterAddr != "audit-writer:9098" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadConfigRejectsABadAuditSourceServiceOnlyWhenAuditIsOn(t *testing.T) {
	setEnv(t, destinationEnv(map[string]string{"NOTIFICATION_ADMIN_AUDIT_SOURCE_SERVICE": "Bad_Name"}))
	if _, err := loadConfig(); err != nil {
		t.Errorf("audit off: %v", err)
	}
	setEnv(t, destinationEnv(map[string]string{
		"NOTIFICATION_ADMIN_AUDIT_SOURCE_SERVICE": "Bad_Name",
		"NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR":    "audit-writer:9098",
	}))
	if _, err := loadConfig(); err == nil {
		t.Error("a bad audit source service with audit on must be refused")
	}
}
