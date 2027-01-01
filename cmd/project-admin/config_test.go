package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/services/project"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()
	vars := map[string]string{
		"PROJECT_ADMIN_DATABASE_URL":                     "postgres://u:p@localhost:5432/project",
		"PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR":          "localhost:8081",
		"PROJECT_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR": "localhost:8094",
		"PROJECT_ADMIN_HYDRA_TOKEN_URL":                  "http://hydra:4444/oauth2/token",
		"PROJECT_ADMIN_HYDRA_CLIENT_ID":                  "project-service",
		"PROJECT_ADMIN_HYDRA_CLIENT_SECRET":              "secret",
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
	if cfg.DatabaseURL != "postgres://u:p@localhost:5432/project" {
		t.Errorf("DatabaseURL = %q", cfg.DatabaseURL)
	}
	if cfg.IAMPlatformAdminAddr != "localhost:8081" {
		t.Errorf("IAMPlatformAdminAddr = %q", cfg.IAMPlatformAdminAddr)
	}
	if cfg.OrganizationPlatformAdminAddr != "localhost:8094" {
		t.Errorf("OrganizationPlatformAdminAddr = %q", cfg.OrganizationPlatformAdminAddr)
	}
	if cfg.HydraTokenURL != "http://hydra:4444/oauth2/token" {
		t.Errorf("HydraTokenURL = %q", cfg.HydraTokenURL)
	}
	if cfg.HydraClientID != "project-service" {
		t.Errorf("HydraClientID = %q", cfg.HydraClientID)
	}
	if cfg.HydraClientSecret != "secret" {
		t.Errorf("HydraClientSecret = %q", cfg.HydraClientSecret)
	}
}

func TestLoadConfig_DefaultsHTTPAddr(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HTTPAddr == "" {
		t.Error("HTTPAddr default is empty")
	}
}

func TestLoadConfig_ParsesHTTPAddrOverride(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_HTTP_ADDR", ":9999")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.HTTPAddr != ":9999" {
		t.Errorf("HTTPAddr = %q, want :9999", cfg.HTTPAddr)
	}
}

func TestLoadConfig_FailsFastOnMissingDatabaseURL(t *testing.T) {
	setRequiredEnv(t)
	os.Unsetenv("PROJECT_ADMIN_DATABASE_URL")

	if _, err := loadConfig(); err == nil {
		t.Fatal("expected an error for missing PROJECT_ADMIN_DATABASE_URL, got nil")
	}
}

func TestLoadConfig_FailsFastOnMissingIAMPlatformAdminAddr(t *testing.T) {
	setRequiredEnv(t)
	os.Unsetenv("PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR")

	if _, err := loadConfig(); err == nil {
		t.Fatal("expected an error for missing PROJECT_ADMIN_IAM_PLATFORM_ADMIN_ADDR, got nil")
	}
}

func TestLoadConfig_FailsFastOnMissingOrganizationPlatformAdminAddr(t *testing.T) {
	setRequiredEnv(t)
	os.Unsetenv("PROJECT_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR")

	if _, err := loadConfig(); err == nil {
		t.Fatal("expected an error for missing PROJECT_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR, got nil")
	}
}

func TestLoadConfig_FailsFastOnMissingHydraCredentials(t *testing.T) {
	for _, missing := range []string{
		"PROJECT_ADMIN_HYDRA_TOKEN_URL",
		"PROJECT_ADMIN_HYDRA_CLIENT_ID",
		"PROJECT_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		t.Run(missing, func(t *testing.T) {
			setRequiredEnv(t)
			os.Unsetenv(missing)

			if _, err := loadConfig(); err == nil {
				t.Fatalf("expected an error for missing %s, got nil", missing)
			}
		})
	}
}

// TestLoadConfig_DefaultsDatabaseMaxConns guards the 2026-09-09
// resource-minimization decision to stop relying on pgxpool's own library
// default (max(4, GOMAXPROCS), which scales with the host's CPU count) and
// instead declare an explicit ceiling sized for Project Service's own
// low-frequency CRUD load (this command's own package doc comment).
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
	t.Setenv("PROJECT_ADMIN_DATABASE_MAX_CONNS", "7")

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
			t.Setenv("PROJECT_ADMIN_DATABASE_MAX_CONNS", v)

			if _, err := loadConfig(); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestLoadConfig_AuditIsOffByDefaultAndSendsAsProject(t *testing.T) {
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
	// registered ("project", RUNBOOK), not with the OTel service name.
	if cfg.AuditSourceService != "project" {
		t.Errorf("AuditSourceService = %q, want project", cfg.AuditSourceService)
	}
}

func TestLoadConfig_ParsesAuditOverrides(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_AUDIT_WRITER_ADDR", "audit-writer:9096")
	t.Setenv("PROJECT_ADMIN_AUDIT_SOURCE_SERVICE", "project-staging")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.AuditWriterAddr != "audit-writer:9096" || cfg.AuditSourceService != "project-staging" {
		t.Errorf("audit config = %q/%q, want audit-writer:9096/project-staging", cfg.AuditWriterAddr, cfg.AuditSourceService)
	}
}

func TestLoadConfig_RejectsAnAuditSourceServiceTheWriterWouldRefuse(t *testing.T) {
	// The writer refuses every event whose source_service is not a lowercase
	// service name, and the sender resends refused batches, so a bad name would
	// only show up later as a growing queue and dropped events. Fail at startup.
	for name, source := range map[string]string{
		"blank":          "   ",
		"uppercase":      "Project",
		"trailing space": "project ",
		"leading hyphen": "-project",
		"underscore":     "project_svc",
		"longer than 63": strings.Repeat("a", 64),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			setRequiredEnv(t)
			t.Setenv("PROJECT_ADMIN_AUDIT_WRITER_ADDR", "audit-writer:9096")
			t.Setenv("PROJECT_ADMIN_AUDIT_SOURCE_SERVICE", source)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatalf("expected an error for PROJECT_ADMIN_AUDIT_SOURCE_SERVICE=%q, got nil", source)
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
	t.Setenv("PROJECT_ADMIN_SHUTDOWN_TIMEOUT", "3s")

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
			t.Setenv("PROJECT_ADMIN_SHUTDOWN_TIMEOUT", value)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatalf("expected an error for PROJECT_ADMIN_SHUTDOWN_TIMEOUT=%q, got nil", value)
			}
		})
	}
}

func TestLoadConfig_IgnoresTheAuditSourceServiceWhileAuditIsOff(t *testing.T) {
	// Arrange: a stray value must not stop a deployment that does not use audit.
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_AUDIT_SOURCE_SERVICE", "Not A Name")

	// Act
	_, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig with audit off: %v", err)
	}
}

func TestLoadConfig_NotificationsAreOffByDefaultAndSendAsProject(t *testing.T) {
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
	// notification-worker compares this with the trusted service name
	// Operators registered ("project", RUNBOOK), not the OTel service name -
	// same registered ServiceAccount the audit sender uses.
	if cfg.NotificationSourceService != "project" {
		t.Errorf("NotificationSourceService = %q, want project", cfg.NotificationSourceService)
	}
}

func TestLoadConfig_ParsesNotificationOverrides(t *testing.T) {
	// Arrange
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_NOTIFICATION_WORKER_ADDR", "notification-worker:9097")
	t.Setenv("PROJECT_ADMIN_NOTIFICATION_SOURCE_SERVICE", "project-staging")

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NotificationWorkerAddr != "notification-worker:9097" || cfg.NotificationSourceService != "project-staging" {
		t.Errorf("notification config = %q/%q, want notification-worker:9097/project-staging", cfg.NotificationWorkerAddr, cfg.NotificationSourceService)
	}
}

func TestLoadConfig_RejectsANotificationSourceServiceTheWorkerWouldRefuse(t *testing.T) {
	// notification-worker refuses every event whose source_service is not a
	// lowercase service name, and the sender resends refused batches, so a bad
	// name would only show up later as a growing queue and dropped events.
	// Fail at startup instead - but only when notifications are on.
	for name, source := range map[string]string{
		"blank":          "   ",
		"uppercase":      "Project",
		"trailing space": "project ",
		"leading hyphen": "-project",
		"underscore":     "project_svc",
		"longer than 63": strings.Repeat("a", 64),
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			setRequiredEnv(t)
			t.Setenv("PROJECT_ADMIN_NOTIFICATION_WORKER_ADDR", "notification-worker:9097")
			t.Setenv("PROJECT_ADMIN_NOTIFICATION_SOURCE_SERVICE", source)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil {
				t.Fatalf("expected an error for PROJECT_ADMIN_NOTIFICATION_SOURCE_SERVICE=%q, got nil", source)
			}
		})
	}
}

func TestLoadConfig_IgnoresTheNotificationSourceServiceWhileNotificationsAreOff(t *testing.T) {
	// Arrange: a stray value must not stop a deployment that does not use
	// notifications.
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_NOTIFICATION_SOURCE_SERVICE", "Not A Name")

	// Act
	_, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig with notifications off: %v", err)
	}
}

func TestLoadConfig_NATSIsOffByDefault(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()

	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NATSURL != "" {
		t.Errorf("NATSURL = %q, want empty (the event bus is opt-in, like audit and notifications)", cfg.NATSURL)
	}
}

func TestLoadConfig_ParsesTheNATSURLAndReplicas(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_NATS_URL", "nats://nats:4222")
	t.Setenv("PROJECT_ADMIN_NATS_REPLICAS", "3")

	cfg, err := loadConfig()

	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.NATSURL != "nats://nats:4222" || cfg.NATSReplicas != 3 {
		t.Errorf("NATS config = %q/%d, want nats://nats:4222 and 3 replicas (ADR-0045: R3 in production)", cfg.NATSURL, cfg.NATSReplicas)
	}
}

func TestLoadConfig_NATSReplicasDefaultsToOneAndRejectsGarbage(t *testing.T) {
	setRequiredEnv(t)
	cfg, err := loadConfig()
	if err != nil || cfg.NATSReplicas != 1 {
		t.Fatalf("default replicas = %d, err %v; want 1", cfg.NATSReplicas, err)
	}

	t.Setenv("PROJECT_ADMIN_NATS_REPLICAS", "many")
	if _, err := loadConfig(); err == nil {
		t.Fatal("loadConfig accepted PROJECT_ADMIN_NATS_REPLICAS=many")
	}
}

func TestLoadConfig_ReadsTheClusterListFilePath(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_CLUSTERS_FILE", "/etc/minerva/clusters/clusters.json")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ClustersFile != "/etc/minerva/clusters/clusters.json" {
		t.Fatalf("ClustersFile = %q", cfg.ClustersFile)
	}
}

func TestLoadConfig_DefaultClusterUnused(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		setRequiredEnv(t)
		t.Setenv("PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED", value)

		cfg, err := loadConfig()

		if err != nil || cfg.DefaultClusterUnused != want {
			t.Errorf("%q: unused = %v, err %v; want %v", value, cfg.DefaultClusterUnused, err, want)
		}
	}
	// A typo must not leave a Platform placing Projects on itself.
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED", "yes")
	if _, err := loadConfig(); err == nil {
		t.Fatal(`loadConfig accepted PROJECT_ADMIN_DEFAULT_CLUSTER_UNUSED="yes"`)
	}
}

func TestLoadConfig_NoClusterListFileLeavesTheListEmpty(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.ClustersFile != "" {
		t.Fatalf("ClustersFile = %q, want none", cfg.ClustersFile)
	}
}

func TestLoadConfig_DefaultsTheCapacityNoticeSettings(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := loadConfig()

	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := project.CapacitySettings{
		StandbyTarget: 1, StandbyLeadDays: 7, HardwareLeadDays: 60, MarginDays: 7,
		MinRemainingUnits: 8000, MinRemainingFunctions: 480,
		AutoActivate: false, ActivateBelow: project.AutoActivationThresholds{Units: 8000, Functions: 480},
	}
	if cfg.Capacity != want {
		t.Errorf("Capacity = %+v, want %+v", cfg.Capacity, want)
	}
}

// Zero is a setting: no spare is kept, a threshold is off.
func TestLoadConfig_OverridesTheCapacityNoticeSettings(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_CAPACITY_STANDBY_TARGET", "0")
	t.Setenv("PROJECT_ADMIN_CAPACITY_STANDBY_LEAD_DAYS", "14")
	t.Setenv("PROJECT_ADMIN_CAPACITY_HARDWARE_LEAD_DAYS", "90")
	t.Setenv("PROJECT_ADMIN_CAPACITY_MARGIN_DAYS", "3")
	t.Setenv("PROJECT_ADMIN_CAPACITY_MIN_REMAINING_UNITS", "0")
	t.Setenv("PROJECT_ADMIN_CAPACITY_MIN_REMAINING_FUNCTIONS", "100")
	t.Setenv("PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE", "true")
	t.Setenv("PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_UNITS", "12000")
	t.Setenv("PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_FUNCTIONS", "0")

	cfg, err := loadConfig()

	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := project.CapacitySettings{
		StandbyTarget: 0, StandbyLeadDays: 14, HardwareLeadDays: 90, MarginDays: 3,
		MinRemainingUnits: 0, MinRemainingFunctions: 100,
		AutoActivate: true, ActivateBelow: project.AutoActivationThresholds{Units: 12000},
	}
	if cfg.Capacity != want {
		t.Errorf("Capacity = %+v, want %+v", cfg.Capacity, want)
	}
}

func TestLoadConfig_RejectsInvalidCapacityNoticeSettings(t *testing.T) {
	for _, name := range []string{
		"PROJECT_ADMIN_CAPACITY_STANDBY_TARGET",
		"PROJECT_ADMIN_CAPACITY_STANDBY_LEAD_DAYS",
		"PROJECT_ADMIN_CAPACITY_HARDWARE_LEAD_DAYS",
		"PROJECT_ADMIN_CAPACITY_MARGIN_DAYS",
		"PROJECT_ADMIN_CAPACITY_MIN_REMAINING_UNITS",
		"PROJECT_ADMIN_CAPACITY_MIN_REMAINING_FUNCTIONS",
		"PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_UNITS",
		"PROJECT_ADMIN_CAPACITY_ACTIVATE_BELOW_FUNCTIONS",
	} {
		for _, value := range []string{"-1", "7d", "1.5"} {
			t.Run(name+"="+value, func(t *testing.T) {
				setRequiredEnv(t)
				t.Setenv(name, value)

				_, err := loadConfig()

				if err == nil || !strings.Contains(err.Error(), name) {
					t.Errorf("loadConfig = %v, want an error naming %s", err, name)
				}
			})
		}
	}
}

// A typo must not silently leave the automatic activation on or off.
func TestLoadConfig_RejectsAnUnreadableAutoActivateSetting(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE", "off")

	_, err := loadConfig()

	if err == nil || !strings.Contains(err.Error(), "PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE") {
		t.Errorf("loadConfig = %v, want an error naming PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE", err)
	}
}
