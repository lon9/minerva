package main

import (
	"maps"
	"strings"
	"testing"
	"time"
)

const (
	testDatabaseURL = "postgres://audit:audit@localhost:5432/audit?sslmode=disable"
	testDSN         = "clickhouse://audit_runtime:pw@localhost:9000/audit"
)

// setEnv sets audit-admin's env vars for one test, clearing everything else
// the config reads so the host environment cannot leak in.
func setEnv(t *testing.T, overrides map[string]string) {
	t.Helper()
	base := map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":             "",
		"AUDIT_ADMIN_DATABASE_MAX_CONNS":       "",
		"AUDIT_ADMIN_HTTP_ADDR":                "",
		"AUDIT_ADMIN_PLATFORM_HTTP_ADDR":       "",
		"AUDIT_ADMIN_SHUTDOWN_TIMEOUT":         "",
		"AUDIT_ADMIN_AUTHZ_FALLBACK_ADDR":      "",
		"AUDIT_ADMIN_INTERNAL_PROJECT_ID":      "",
		"AUDIT_ADMIN_ARCHIVE_PUBLIC_KEYS_FILE": "",
		"AUDIT_CLICKHOUSE_DSN":                 "",
		"AUDIT_CLICKHOUSE_MIGRATE_DSN":         "",
		"IAM_NODEAGENT_SOCKET_PATH":            "",

		"AUDIT_ADMIN_AUDIT_WRITER_ADDR":       "",
		"AUDIT_ADMIN_AUDIT_SOURCE_SERVICE":    "",
		"AUDIT_ADMIN_STORAGE_ADDR":            "",
		"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":         "",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":         "",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET":     "",
	}
	maps.Copy(base, overrides)
	for k, v := range base {
		t.Setenv(k, v)
	}
}

func TestLoadConfigAppliesDefaults(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL": testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":     testDSN,
	})

	// Act
	cfg, err := loadConfig()

	// Assert: the authz defaults match cmd/iam-admin and cmd/project-admin, so
	// every pkg/authz.Dial caller on a node reaches the same Node Agent.
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := config{
		DatabaseURL:      testDatabaseURL,
		DatabaseMaxConns: 5,
		HTTPAddr:         ":8086",
		// AuditPlatformAdminService's own internal-only listener; distinct from the
		// other cmd/ processes' ports.
		PlatformHTTPAddr: ":8088",
		// 20s drain + 5s observability flush must fit Kubernetes' default 30s
		// terminationGracePeriodSeconds.
		ShutdownTimeout:          20 * time.Second,
		ClickHouseDSN:            testDSN,
		AuthzNodeAgentSocketPath: "/tmp/minerva-iam-authz.sock",
		AuthzFallbackAddr:        "localhost:9095",
		// The seeded internal Project, the same default as audit-writer.
		InternalProjectID: "00000000-0000-0000-0000-000000000000",
		// The service_name the Operator registers the Audit Log Service under
		// (scripts/dev-bootstrap.sh); recording is off until a writer is set.
		AuditSourceService: "audit",
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigReadsOverrides(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":        testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":            testDSN,
		"AUDIT_ADMIN_DATABASE_MAX_CONNS":  "9",
		"AUDIT_ADMIN_HTTP_ADDR":           ":18086",
		"AUDIT_ADMIN_PLATFORM_HTTP_ADDR":  ":18088",
		"AUDIT_ADMIN_SHUTDOWN_TIMEOUT":    "10s",
		"AUDIT_ADMIN_AUTHZ_FALLBACK_ADDR": "iam-authz:9095",
		"AUDIT_ADMIN_INTERNAL_PROJECT_ID": "11111111-1111-1111-1111-111111111111",
		"IAM_NODEAGENT_SOCKET_PATH":       "/run/minerva/authz.sock",
	})

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := config{
		DatabaseURL:              testDatabaseURL,
		DatabaseMaxConns:         9,
		HTTPAddr:                 ":18086",
		PlatformHTTPAddr:         ":18088",
		ShutdownTimeout:          10 * time.Second,
		ClickHouseDSN:            testDSN,
		AuthzNodeAgentSocketPath: "/run/minerva/authz.sock",
		AuthzFallbackAddr:        "iam-authz:9095",
		InternalProjectID:        "11111111-1111-1111-1111-111111111111",
		AuditSourceService:       "audit",
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigRequiresBothDataStores(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		missing string
	}{
		{"no postgres url", map[string]string{"AUDIT_CLICKHOUSE_DSN": testDSN}, "AUDIT_ADMIN_DATABASE_URL"},
		{"no clickhouse dsn", map[string]string{"AUDIT_ADMIN_DATABASE_URL": testDatabaseURL}, "AUDIT_CLICKHOUSE_DSN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			setEnv(t, tt.env)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), tt.missing) {
				t.Fatalf("err = %v, want it to name %s", err, tt.missing)
			}
		})
	}
}

func TestLoadConfigRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		env   string
		value string
	}{
		{"max conns zero", "AUDIT_ADMIN_DATABASE_MAX_CONNS", "0"},
		{"max conns not a number", "AUDIT_ADMIN_DATABASE_MAX_CONNS", "many"},
		{"shutdown timeout not a duration", "AUDIT_ADMIN_SHUTDOWN_TIMEOUT", "later"},
		{"shutdown timeout zero", "AUDIT_ADMIN_SHUTDOWN_TIMEOUT", "0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			setEnv(t, map[string]string{
				"AUDIT_ADMIN_DATABASE_URL": testDatabaseURL,
				"AUDIT_CLICKHOUSE_DSN":     testDSN,
				tt.env:                     tt.value,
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
	// Arrange: an invalid value alongside two URLs carrying passwords.
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":       "postgres://audit:pgs3cret@localhost:5432/audit",
		"AUDIT_CLICKHOUSE_DSN":           "clickhouse://audit_runtime:chs3cret@localhost:9000/audit",
		"AUDIT_ADMIN_DATABASE_MAX_CONNS": "0",
	})

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil {
		t.Fatal("loadConfig succeeded with an invalid value")
	}
	if strings.Contains(err.Error(), "pgs3cret") || strings.Contains(err.Error(), "chs3cret") {
		t.Fatalf("error leaks a credential: %v", err)
	}
}

const testMigrateDSN = "clickhouse://audit_migrate:pw@localhost:9000"

func TestLoadMigrateConfigReadsBothStoresAndNeedsNoRuntimeDSN(t *testing.T) {
	// Arrange: the migrate Job holds the DDL credential only; it must not need
	// (or be given) the runtime user's AUDIT_CLICKHOUSE_DSN.
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":     testDatabaseURL,
		"AUDIT_CLICKHOUSE_MIGRATE_DSN": testMigrateDSN,
	})

	// Act
	cfg, err := loadMigrateConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadMigrateConfig: %v", err)
	}
	want := migrateConfig{DatabaseURL: testDatabaseURL, ClickHouseMigrateDSN: testMigrateDSN}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadMigrateConfigRequiresBothStores(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		missing string
	}{
		{"no postgres url", map[string]string{"AUDIT_CLICKHOUSE_MIGRATE_DSN": testMigrateDSN}, "AUDIT_ADMIN_DATABASE_URL"},
		{"no migrate dsn", map[string]string{"AUDIT_ADMIN_DATABASE_URL": testDatabaseURL}, "AUDIT_CLICKHOUSE_MIGRATE_DSN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			setEnv(t, tt.env)

			// Act
			_, err := loadMigrateConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), tt.missing) {
				t.Fatalf("err = %v, want it to name %s", err, tt.missing)
			}
		})
	}
}

func TestLoadConfigLeavesArchiveVerificationOffWhenStorageAddrIsUnset(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL": testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":     testDSN,
	})

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.Archive.Enabled() {
		t.Fatalf("Archive.Enabled() = true with AUDIT_ADMIN_STORAGE_ADDR unset: %+v", cfg.Archive)
	}
}

func TestLoadConfigReadsTheArchiveVerificationSettings(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":            testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":                testDSN,
		"AUDIT_ADMIN_STORAGE_ADDR":            "localhost:8000",
		"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:8001",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":         "audit-log-service",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET":     "s3cret",
	})

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := archiveConfig{
		StorageAddr:          "localhost:8000",
		IAMPlatformAdminAddr: "localhost:8001",
		HydraTokenURL:        "http://localhost:4444/oauth2/token",
		HydraClientID:        "audit-log-service",
		HydraClientSecret:    "s3cret",
	}
	if !cfg.Archive.Enabled() || cfg.Archive != want {
		t.Fatalf("Archive = %+v, want %+v", cfg.Archive, want)
	}
}

func TestLoadConfigRequiresTheRestOfTheArchiveSettingsOnceStorageAddrIsSet(t *testing.T) {
	complete := map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":            testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":                testDSN,
		"AUDIT_ADMIN_STORAGE_ADDR":            "localhost:8000",
		"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "localhost:8001",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":         "http://localhost:4444/oauth2/token",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":         "audit-log-service",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET":     "s3cret",
	}
	for _, missing := range []string{
		"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		t.Run(missing, func(t *testing.T) {
			// Arrange
			env := map[string]string{}
			maps.Copy(env, complete)
			env[missing] = ""
			setEnv(t, env)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Fatalf("loadConfig err = %v, want it to name %s", err, missing)
			}
			if strings.Contains(err.Error(), "s3cret") {
				t.Fatalf("error leaks the client secret: %v", err)
			}
		})
	}
}

func TestLoadConfigReadsTheAuditRecordingSettings(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":         testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":             testDSN,
		"AUDIT_ADMIN_AUDIT_WRITER_ADDR":    "localhost:9097",
		"AUDIT_ADMIN_AUDIT_SOURCE_SERVICE": "audit-admin",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":      "http://localhost:4444/oauth2/token",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":      "audit-log-service",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET":  "s3cret",
	})

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.AuditWriterAddr != "localhost:9097" || cfg.AuditSourceService != "audit-admin" {
		t.Fatalf("audit recording = %q / %q", cfg.AuditWriterAddr, cfg.AuditSourceService)
	}
	if cfg.Archive.Enabled() {
		t.Fatalf("audit recording alone must not turn archive verification on: %+v", cfg.Archive)
	}
}

func TestLoadConfigRequiresTheHydraClientOnceTheAuditWriterIsSet(t *testing.T) {
	complete := map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":        testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":            testDSN,
		"AUDIT_ADMIN_AUDIT_WRITER_ADDR":   "localhost:9097",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":     "http://localhost:4444/oauth2/token",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":     "audit-log-service",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET": "s3cret",
	}
	for _, missing := range []string{
		"AUDIT_ADMIN_HYDRA_TOKEN_URL",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET",
	} {
		t.Run(missing, func(t *testing.T) {
			env := map[string]string{}
			maps.Copy(env, complete)
			env[missing] = ""
			setEnv(t, env)

			_, err := loadConfig()

			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Fatalf("loadConfig err = %v, want it to name %s", err, missing)
			}
			if strings.Contains(err.Error(), "s3cret") {
				t.Fatalf("error leaks the client secret: %v", err)
			}
		})
	}
}

func TestLoadConfigRejectsASourceServiceTheWriterWouldRefuse(t *testing.T) {
	// The writer refuses every event of a bad source_service and the sender
	// resends refused batches: it must fail at startup, not as a growing queue.
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":         testDatabaseURL,
		"AUDIT_CLICKHOUSE_DSN":             testDSN,
		"AUDIT_ADMIN_AUDIT_WRITER_ADDR":    "localhost:9097",
		"AUDIT_ADMIN_AUDIT_SOURCE_SERVICE": "Audit Admin",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":      "http://localhost:4444/oauth2/token",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":      "audit-log-service",
		"AUDIT_ADMIN_HYDRA_CLIENT_SECRET":  "s3cret",
	})

	_, err := loadConfig()

	if err == nil || !strings.Contains(err.Error(), "AUDIT_ADMIN_AUDIT_SOURCE_SERVICE") {
		t.Fatalf("loadConfig err = %v, want it to name AUDIT_ADMIN_AUDIT_SOURCE_SERVICE", err)
	}
}
