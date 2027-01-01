package main

import (
	"maps"
	"strings"
	"testing"
	"time"
)

const (
	testDSN         = "clickhouse://audit_runtime:pw@localhost:9000/audit"
	testDatabaseURL = "postgres://audit_writer:pw@localhost:5432/audit?sslmode=disable"
	testJWKSURL     = "http://localhost:4444/.well-known/jwks.json"
	testJWTIssuer   = "http://localhost:4444/"
)

// requiredEnv is the minimum a writer needs to start, with overrides on top.
func requiredEnv(overrides map[string]string) map[string]string {
	env := map[string]string{
		"AUDIT_CLICKHOUSE_DSN":      testDSN,
		"AUDIT_WRITER_DATABASE_URL": testDatabaseURL,
		"AUDIT_WRITER_JWKS_URL":     testJWKSURL,
		"AUDIT_WRITER_JWT_ISSUER":   testJWTIssuer,
	}
	maps.Copy(env, overrides)
	return env
}

// setEnv sets the writer's env vars for one test, clearing everything else the
// config reads so the host environment cannot leak in.
func setEnv(t *testing.T, overrides map[string]string) {
	t.Helper()
	base := map[string]string{
		"AUDIT_CLICKHOUSE_DSN":                      "",
		"AUDIT_WRITER_DATABASE_URL":                 "",
		"AUDIT_WRITER_JWKS_URL":                     "",
		"AUDIT_WRITER_JWT_ISSUER":                   "",
		"AUDIT_WRITER_JWT_AUDIENCE":                 "",
		"AUDIT_WRITER_GRPC_ADDR":                    "",
		"AUDIT_WRITER_METRICS_ADDR":                 "",
		"AUDIT_WRITER_INSERT_QUORUM":                "",
		"AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE":      "",
		"AUDIT_WRITER_SHUTDOWN_TIMEOUT":             "",
		"AUDIT_WRITER_MAX_BATCH_EVENTS":             "",
		"AUDIT_WRITER_BATCH_MAX_WAIT":               "",
		"AUDIT_WRITER_MAX_EVENTS_PER_REQUEST":       "",
		"AUDIT_WRITER_RATE_LIMIT_EVENTS_PER_SECOND": "",
		"AUDIT_WRITER_RATE_LIMIT_BURST":             "",
		"AUDIT_WRITER_INTERNAL_PROJECT_ID":          "",
		"AUDIT_WRITER_PPROF_ENABLED":                "",
	}
	maps.Copy(base, overrides)
	for k, v := range base {
		t.Setenv(k, v)
	}
}

func TestLoadConfigAppliesDefaults(t *testing.T) {
	// Arrange
	setEnv(t, requiredEnv(nil))

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := config{
		ClickHouseDSN: testDSN,
		DatabaseURL:   testDatabaseURL,
		JWKSURL:       testJWKSURL,
		JWTIssuer:     testJWTIssuer,
		// The ingest-only audience of ADR-0050 Decision 5, distinct from the
		// gateway's: a tenant-facing token must not be accepted by the writer.
		JWTAudience:          "minerva-audit-ingest",
		GRPCAddr:             ":9096",
		MetricsAddr:          ":8087",
		InsertQuorum:         1,
		GRPCMaxConnectionAge: 5 * time.Minute,
		// 20s drain + 5s observability flush must fit Kubernetes' default 30s
		// terminationGracePeriodSeconds.
		ShutdownTimeout:     20 * time.Second,
		MaxBatchEvents:      5000,
		BatchMaxWait:        50 * time.Millisecond,
		MaxEventsPerRequest: 1000,
		// Provisional until the Phase 2 benchmark fixes it (audit-log-design.md 6章).
		RateLimitEventsPerSecond: 5000,
		RateLimitBurst:           10000,
		// The seeded internal Project (ADR-0025), whose events are pinned to 365d.
		InternalProjectID: "00000000-0000-0000-0000-000000000000",
		// Off by default: it reveals runtime internals, so it is opt-in only for
		// a local load-test session (2026-09-26 perf-testing decision).
		PprofEnabled: false,
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigReadsOverrides(t *testing.T) {
	// Arrange
	setEnv(t, requiredEnv(map[string]string{
		"AUDIT_WRITER_JWKS_URL":                     "http://hydra:4444/.well-known/jwks.json",
		"AUDIT_WRITER_JWT_ISSUER":                   "http://hydra:4444/",
		"AUDIT_WRITER_JWT_AUDIENCE":                 "audit-ingest-staging",
		"AUDIT_WRITER_GRPC_ADDR":                    ":19096",
		"AUDIT_WRITER_METRICS_ADDR":                 ":18087",
		"AUDIT_WRITER_INSERT_QUORUM":                "2",
		"AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE":      "90s",
		"AUDIT_WRITER_SHUTDOWN_TIMEOUT":             "10s",
		"AUDIT_WRITER_MAX_BATCH_EVENTS":             "2000",
		"AUDIT_WRITER_BATCH_MAX_WAIT":               "20ms",
		"AUDIT_WRITER_MAX_EVENTS_PER_REQUEST":       "500",
		"AUDIT_WRITER_RATE_LIMIT_EVENTS_PER_SECOND": "800",
		"AUDIT_WRITER_RATE_LIMIT_BURST":             "1600",
		"AUDIT_WRITER_INTERNAL_PROJECT_ID":          "internal-project",
		"AUDIT_WRITER_PPROF_ENABLED":                "true",
	}))

	// Act
	cfg, err := loadConfig()

	// Assert
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	want := config{
		ClickHouseDSN:            testDSN,
		DatabaseURL:              testDatabaseURL,
		JWKSURL:                  "http://hydra:4444/.well-known/jwks.json",
		JWTIssuer:                "http://hydra:4444/",
		JWTAudience:              "audit-ingest-staging",
		GRPCAddr:                 ":19096",
		MetricsAddr:              ":18087",
		InsertQuorum:             2,
		GRPCMaxConnectionAge:     90 * time.Second,
		ShutdownTimeout:          10 * time.Second,
		MaxBatchEvents:           2000,
		BatchMaxWait:             20 * time.Millisecond,
		MaxEventsPerRequest:      500,
		RateLimitEventsPerSecond: 800,
		RateLimitBurst:           1600,
		InternalProjectID:        "internal-project",
		PprofEnabled:             true,
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadConfigRejectsAnInvalidPprofEnabledValue(t *testing.T) {
	// Arrange
	setEnv(t, requiredEnv(map[string]string{"AUDIT_WRITER_PPROF_ENABLED": "sure"}))

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_WRITER_PPROF_ENABLED") {
		t.Fatalf("err = %v, want it to name AUDIT_WRITER_PPROF_ENABLED", err)
	}
}

func TestLoadConfigRequiresTheClickHouseDSN(t *testing.T) {
	// Arrange
	setEnv(t, nil)

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_CLICKHOUSE_DSN") {
		t.Fatalf("err = %v, want it to name AUDIT_CLICKHOUSE_DSN", err)
	}
}

// The writer reads retention policies from Postgres (audit-log-design.md 4.2節).
func TestLoadConfigRequiresTheDatabaseURL(t *testing.T) {
	// Arrange
	setEnv(t, map[string]string{"AUDIT_CLICKHOUSE_DSN": testDSN})

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_WRITER_DATABASE_URL") {
		t.Fatalf("err = %v, want it to name AUDIT_WRITER_DATABASE_URL", err)
	}
}

// The writer verifies ingest tokens itself (ADR-0050): with no JWKS URL or
// issuer it could not tell a genuine sender from anyone else, so it must not
// start rather than fall back to accepting unauthenticated calls.
func TestLoadConfigRequiresTheTokenVerificationSettings(t *testing.T) {
	for _, missing := range []string{"AUDIT_WRITER_JWKS_URL", "AUDIT_WRITER_JWT_ISSUER"} {
		t.Run(missing, func(t *testing.T) {
			// Arrange
			env := requiredEnv(nil)
			delete(env, missing)
			setEnv(t, env)

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Fatalf("err = %v, want it to name %s", err, missing)
			}
		})
	}
}

func TestLoadConfigRefusesToDisableTheAudienceCheck(t *testing.T) {
	// Arrange: tokenverify treats an empty audience as "do not check", which
	// would let a tenant-facing token through. An unset variable takes the
	// default; there must be no way to configure the empty value.
	setEnv(t, requiredEnv(map[string]string{"AUDIT_WRITER_JWT_AUDIENCE": "  "}))

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_WRITER_JWT_AUDIENCE") {
		t.Fatalf("err = %v, want it to name AUDIT_WRITER_JWT_AUDIENCE", err)
	}
}

func TestLoadConfigRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		value   string
		wantErr string
	}{
		{"quorum zero", "AUDIT_WRITER_INSERT_QUORUM", "0", "AUDIT_WRITER_INSERT_QUORUM"},
		{"quorum negative", "AUDIT_WRITER_INSERT_QUORUM", "-1", "AUDIT_WRITER_INSERT_QUORUM"},
		{"quorum not a number", "AUDIT_WRITER_INSERT_QUORUM", "two", "AUDIT_WRITER_INSERT_QUORUM"},
		{"max connection age not a duration", "AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE", "soon", "AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE"},
		// A zero/negative age disables connection recycling, which is what lets
		// clients follow writer scale-out (ADR-0048), so it must be refused.
		{"max connection age zero", "AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE", "0s", "AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE"},
		{"max connection age negative", "AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE", "-1m", "AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE"},
		{"shutdown timeout not a duration", "AUDIT_WRITER_SHUTDOWN_TIMEOUT", "later", "AUDIT_WRITER_SHUTDOWN_TIMEOUT"},
		{"shutdown timeout zero", "AUDIT_WRITER_SHUTDOWN_TIMEOUT", "0s", "AUDIT_WRITER_SHUTDOWN_TIMEOUT"},
		{"max batch events zero", "AUDIT_WRITER_MAX_BATCH_EVENTS", "0", "AUDIT_WRITER_MAX_BATCH_EVENTS"},
		{"batch max wait not a duration", "AUDIT_WRITER_BATCH_MAX_WAIT", "fast", "AUDIT_WRITER_BATCH_MAX_WAIT"},
		{"batch max wait zero", "AUDIT_WRITER_BATCH_MAX_WAIT", "0s", "AUDIT_WRITER_BATCH_MAX_WAIT"},
		{"max events per request negative", "AUDIT_WRITER_MAX_EVENTS_PER_REQUEST", "-5", "AUDIT_WRITER_MAX_EVENTS_PER_REQUEST"},
		{"rate limit zero", "AUDIT_WRITER_RATE_LIMIT_EVENTS_PER_SECOND", "0", "AUDIT_WRITER_RATE_LIMIT_EVENTS_PER_SECOND"},
		// A request larger than the burst could never be admitted (ratelimit.go).
		{"burst below the request size", "AUDIT_WRITER_RATE_LIMIT_BURST", "999", "AUDIT_WRITER_RATE_LIMIT_BURST"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			setEnv(t, requiredEnv(map[string]string{tt.env: tt.value}))

			// Act
			_, err := loadConfig()

			// Assert
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to name %s", err, tt.wantErr)
			}
		})
	}
}

func TestLoadConfigErrorsNeverEchoTheDSN(t *testing.T) {
	// Arrange: an invalid quorum alongside a DSN carrying a password.
	setEnv(t, requiredEnv(map[string]string{
		"AUDIT_CLICKHOUSE_DSN":       "clickhouse://audit_runtime:s3cret@localhost:9000/audit",
		"AUDIT_WRITER_DATABASE_URL":  "postgres://audit_writer:pg-s3cret@localhost:5432/audit",
		"AUDIT_WRITER_INSERT_QUORUM": "0",
	}))

	// Act
	_, err := loadConfig()

	// Assert
	if err == nil {
		t.Fatal("loadConfig succeeded with an invalid quorum")
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("error leaks the DSN password: %v", err)
	}
}
