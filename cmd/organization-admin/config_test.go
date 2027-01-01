package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ORGANIZATION_ADMIN_DATABASE_URL", "postgres://u:p@localhost:5432/organization")
	t.Setenv("ORGANIZATION_ADMIN_JWKS_URL", "http://localhost:4444/.well-known/jwks.json")
	t.Setenv("ORGANIZATION_ADMIN_JWT_ISSUER", "http://localhost:4444/")
	t.Setenv("ORGANIZATION_ADMIN_JWT_AUDIENCE", "minerva-gateway")
}

func TestLoadConfig_FailsFastOnMissingJWTVerifierVars(t *testing.T) {
	for _, key := range []string{
		"ORGANIZATION_ADMIN_JWKS_URL",
		"ORGANIZATION_ADMIN_JWT_ISSUER",
		"ORGANIZATION_ADMIN_JWT_AUDIENCE",
	} {
		t.Run(key, func(t *testing.T) {
			setRequiredEnv(t)
			os.Unsetenv(key)

			if _, err := loadConfig(); err == nil {
				t.Fatalf("expected an error for missing %s, got nil", key)
			}
		})
	}
}

func TestLoadConfig_SucceedsWithAllRequiredVarsSet(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.DatabaseURL != "postgres://u:p@localhost:5432/organization" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
}

func TestLoadConfig_DefaultsHTTPAddrAndPlatformHTTPAddr(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HTTPAddr == "" {
		t.Error("HTTPAddr default is empty")
	}
	if cfg.PlatformHTTPAddr == "" {
		t.Error("PlatformHTTPAddr default is empty")
	}
	if cfg.HTTPAddr == cfg.PlatformHTTPAddr {
		t.Errorf("HTTPAddr and PlatformHTTPAddr must differ, both = %q", cfg.HTTPAddr)
	}
}

func TestLoadConfig_ParsesHTTPAddrOverrides(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("ORGANIZATION_ADMIN_HTTP_ADDR", ":9999")
	t.Setenv("ORGANIZATION_ADMIN_PLATFORM_HTTP_ADDR", ":9998")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HTTPAddr != ":9999" {
		t.Errorf("HTTPAddr = %q, want :9999", cfg.HTTPAddr)
	}
	if cfg.PlatformHTTPAddr != ":9998" {
		t.Errorf("PlatformHTTPAddr = %q, want :9998", cfg.PlatformHTTPAddr)
	}
}

func TestLoadConfig_FailsFastOnMissingDatabaseURL(t *testing.T) {
	setRequiredEnv(t)
	os.Unsetenv("ORGANIZATION_ADMIN_DATABASE_URL")

	if _, err := loadConfig(); err == nil {
		t.Fatal("expected an error for missing ORGANIZATION_ADMIN_DATABASE_URL, got nil")
	}
}

// TestLoadConfig_DefaultsDatabaseMaxConns guards Organization Service's own
// low-frequency CRUD workload sizing (mirrors cmd/project-admin's identical
// 2026-09-09 resource-minimization decision), rather than relying on
// pgxpool's own library default (max(4, GOMAXPROCS)).
func TestLoadConfig_DefaultsDatabaseMaxConns(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.DatabaseMaxConns <= 0 {
		t.Errorf("DatabaseMaxConns = %d, want > 0", cfg.DatabaseMaxConns)
	}
}

func TestLoadConfig_OverridesDatabaseMaxConnsFromEnv(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("ORGANIZATION_ADMIN_DATABASE_MAX_CONNS", "7")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.DatabaseMaxConns != 7 {
		t.Errorf("DatabaseMaxConns = %d, want 7", cfg.DatabaseMaxConns)
	}
}

func TestLoadConfig_FailsFastOnInvalidDatabaseMaxConns(t *testing.T) {
	for _, v := range []string{"not-a-number", "0"} {
		t.Run(v, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("ORGANIZATION_ADMIN_DATABASE_MAX_CONNS", v)

			if _, err := loadConfig(); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestLoadConfig_AuditIsOffByDefaultAndSendsAsOrganization(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.AuditWriterAddr != "" {
		t.Errorf("AuditWriterAddr = %q, want empty (audit is opt-in)", cfg.AuditWriterAddr)
	}
	// The writer compares this with the trusted service name Operators
	// registered ("organization", RUNBOOK), not with the OTel service name.
	if cfg.AuditSourceService != "organization" {
		t.Errorf("AuditSourceService = %q, want organization", cfg.AuditSourceService)
	}
}

func TestLoadConfig_ParsesAuditOverrides(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("ORGANIZATION_ADMIN_AUDIT_WRITER_ADDR", "audit-writer:9096")
	t.Setenv("ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE", "organization-staging")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.AuditWriterAddr != "audit-writer:9096" || cfg.AuditSourceService != "organization-staging" {
		t.Errorf("audit config = %q/%q, want audit-writer:9096/organization-staging", cfg.AuditWriterAddr, cfg.AuditSourceService)
	}
}

func TestLoadConfig_RejectsAnAuditSourceServiceTheWriterWouldRefuse(t *testing.T) {
	// The writer refuses every event whose source_service is not a lowercase
	// service name, and the sender resends refused batches, so a bad name would
	// only show up later as a growing queue and dropped events. Fail at startup.
	for name, source := range map[string]string{
		"blank":          "   ",
		"uppercase":      "Organization",
		"trailing space": "organization ",
		"leading hyphen": "-organization",
		"underscore":     "organization_svc",
		"longer than 63": strings.Repeat("a", 64),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			setRequiredEnv(t)
			t.Setenv("ORGANIZATION_ADMIN_AUDIT_WRITER_ADDR", "audit-writer:9096")
			t.Setenv("ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE", source)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatalf("expected an error for ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE=%q, got nil", source)
			}
		})
	}
}

func TestLoadConfig_IgnoresTheAuditSourceServiceWhileAuditIsOff(t *testing.T) {
	// Arrange: a stray value must not stop a deployment that does not use audit.
	setRequiredEnv(t)
	t.Setenv("ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE", "Not A Name")

	// Act
	_, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig with audit off: %v", err)
	}
}

func TestLoadConfig_NotificationsAreOffByDefaultAndSendAsOrganization(t *testing.T) {
	// Arrange
	setRequiredEnv(t)

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NotificationWorkerAddr != "" {
		t.Errorf("NotificationWorkerAddr = %q, want empty (notifications are opt-in)", cfg.NotificationWorkerAddr)
	}
	if cfg.NotificationSourceService != "organization" {
		t.Errorf("NotificationSourceService = %q, want organization", cfg.NotificationSourceService)
	}
}

func TestLoadConfig_ParsesNotificationOverrides(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("ORGANIZATION_ADMIN_NOTIFICATION_WORKER_ADDR", "notification-worker:9097")
	t.Setenv("ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE", "organization-staging")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NotificationWorkerAddr != "notification-worker:9097" || cfg.NotificationSourceService != "organization-staging" {
		t.Errorf("notification config = %q/%q, want notification-worker:9097/organization-staging", cfg.NotificationWorkerAddr, cfg.NotificationSourceService)
	}
}

func TestLoadConfig_RejectsANotificationSourceServiceTheWorkerWouldRefuse(t *testing.T) {
	for name, source := range map[string]string{
		"blank":          "   ",
		"uppercase":      "Organization",
		"trailing space": "organization ",
		"leading hyphen": "-organization",
		"underscore":     "organization_svc",
		"longer than 63": strings.Repeat("a", 64),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			setRequiredEnv(t)
			t.Setenv("ORGANIZATION_ADMIN_NOTIFICATION_WORKER_ADDR", "notification-worker:9097")
			t.Setenv("ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE", source)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatalf("expected an error for ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE=%q, got nil", source)
			}
		})
	}
}

func TestLoadConfig_IgnoresTheNotificationSourceServiceWhileNotificationsAreOff(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE", "Not A Name")

	// Act
	_, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig with notifications off: %v", err)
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
	t.Setenv("ORGANIZATION_ADMIN_SHUTDOWN_TIMEOUT", "3s")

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
			t.Setenv("ORGANIZATION_ADMIN_SHUTDOWN_TIMEOUT", value)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatalf("expected an error for ORGANIZATION_ADMIN_SHUTDOWN_TIMEOUT=%q, got nil", value)
			}
		})
	}
}

// TestLoadConfig_DefaultsInternalProjectID guards the fixed platform-scope
// internal Project id (ADR-0025's seeded Project) that Organization audit
// events are scoped to (services/organization/audit.go's recordEvent),
// mirroring cmd/audit-admin's identical AUDIT_ADMIN_INTERNAL_PROJECT_ID
// convention: configurable, not a hardcoded constant, so it can be
// overridden if an environment ever seeds a different id.
func TestLoadConfig_DefaultsInternalProjectID(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.InternalProjectID != "00000000-0000-0000-0000-000000000000" {
		t.Errorf("InternalProjectID = %q, want the seeded internal Project id", cfg.InternalProjectID)
	}
}

func TestLoadConfig_ParsesInternalProjectIDOverride(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("ORGANIZATION_ADMIN_INTERNAL_PROJECT_ID", "custom-internal-project")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.InternalProjectID != "custom-internal-project" {
		t.Errorf("InternalProjectID = %q, want custom-internal-project", cfg.InternalProjectID)
	}
}

// TestLoadConfig_HydraCredentialsAreOptionalWithNoOutboundSender guards a
// deployment with both audit and notifications off: unlike cmd/project-admin
// (which always calls IamPlatformAdminService via a Hydra-authenticated
// client), Organization Service makes no unconditional outbound call at all
// (ADR-0058: no IAM Authz CheckPermission either), so Hydra credentials must
// not be required unless something actually needs them.
func TestLoadConfig_HydraCredentialsAreOptionalWithNoOutboundSender(t *testing.T) {
	setRequiredEnv(t)

	if _, err := loadConfig(); err != nil {
		t.Fatalf("loadConfig with no Hydra credentials and no outbound sender configured: %v", err)
	}
}

func TestLoadConfig_IAMPlatformAddrIsOptionalAndNeedsTheTrustedServiceAccountWhenSet(t *testing.T) {
	setRequiredEnv(t)
	os.Unsetenv("ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR")
	cfg, err := loadConfig()
	if err != nil || cfg.IAMPlatformAddr != "" {
		t.Fatalf("unset: cfg.IAMPlatformAddr=%q err=%v, want empty and no error", cfg.IAMPlatformAddr, err)
	}

	t.Setenv("ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR", "iam-admin.iam:8083")
	t.Setenv("ORGANIZATION_ADMIN_HYDRA_TOKEN_URL", "")
	if _, err := loadConfig(); err == nil {
		t.Fatal("want an error: removing excluded members' access calls IAM as the trusted ServiceAccount, which needs the Hydra credentials")
	}

	t.Setenv("ORGANIZATION_ADMIN_HYDRA_TOKEN_URL", "http://hydra/oauth2/token")
	t.Setenv("ORGANIZATION_ADMIN_HYDRA_CLIENT_ID", "id")
	t.Setenv("ORGANIZATION_ADMIN_HYDRA_CLIENT_SECRET", "secret")
	cfg, err = loadConfig()
	if err != nil || cfg.IAMPlatformAddr != "iam-admin.iam:8083" {
		t.Fatalf("set: cfg.IAMPlatformAddr=%q err=%v", cfg.IAMPlatformAddr, err)
	}
}
