package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/lon9/minerva/pkg/envconfig"
)

// defaultDatabaseMaxConns replaces pgxpool's own library default
// (max(4, GOMAXPROCS)), which scales with the host's CPU count rather than
// this service's actual concurrency needs (2026-09-09 resource-minimization
// architecture decision). IAM Authz is the authorization hot path (ADR-0005)
// but most reads are absorbed by L1 (Node Agent)/L2 (Valkey) before ever
// reaching Postgres, so Postgres concurrency stays modest.
//
// defaultValkeyPipelineMultiplex is valkey-go's ClientOption.PipelineMultiplex
// (ADR-0032): unlike go-redis's PoolSize (which this service previously
// sized higher than IAM Admin's, since Valkey is the L2 cache every miss and
// every RoleBinding-change invalidation touches directly, ADR-0011),
// valkey-go already multiplexes many concurrent commands over a single TCP
// connection via pipelining, so the same "hot path needs more capacity"
// reasoning does not carry over the same way - 0 (2^0 = 1 connection) is
// enough for this service's current concurrency needs.
const (
	defaultDatabaseMaxConns        = 10
	defaultValkeyPipelineMultiplex = 0
)

// Default limits on one user's calls through one MCP client (ADR-0162). The
// MCP adapter's wait tool makes 30 calls a minute, and the busiest measured
// agent run about 23.
const (
	defaultMCPRateLimitPerMinute = 300
	defaultMCPRateLimitPerHour   = 3000
	// Default limits on one user's calls through all their MCP clients together:
	// three clients at their own limit (ADR-0165).
	defaultMCPUserRateLimitPerMinute = 900
	defaultMCPUserRateLimitPerHour   = 9000
)

// config holds cmd/iam-authz's env-derived wiring: where to reach Postgres
// (L3, source of truth), Valkey (L2 cache, ADR-0032), and the
// JWKS/issuer/audience ForwardAuth's JWT verifier needs to check tokens
// Hydra issues (design doc 3, 6.3). There is no existing env-config
// convention elsewhere in this repo (no cmd/ existed before this
// entrypoint) - this establishes one.
type config struct {
	DatabaseURL string
	// DatabaseMaxConns bounds pgxpool's connection pool (see
	// defaultDatabaseMaxConns's doc comment for why this is explicit rather
	// than left at pgxpool's own default).
	DatabaseMaxConns int32
	ValkeyAddr       string
	// ValkeyUsername and ValkeyPassword name this service\'s ACL user on a shared
	// Valkey (ADR-0158). Both empty connects without authentication.
	ValkeyUsername string
	ValkeyPassword string
	// ValkeyPipelineMultiplex bounds valkey-go's connection multiplexing
	// (see defaultValkeyPipelineMultiplex's doc comment).
	ValkeyPipelineMultiplex int
	GRPCAddr                string
	HTTPAddr                string
	JWKSURL                 string
	JWTIssuer               string
	JWTAudience             string
	// MCPRateLimitPerMinute and MCPRateLimitPerHour cap one user's calls
	// through one MCP client (ADR-0162); 0 turns that limit off.
	MCPRateLimitPerMinute int
	MCPRateLimitPerHour   int
	// MCPUserRateLimitPerMinute and MCPUserRateLimitPerHour cap one user's calls
	// through all their MCP clients together; 0 turns that limit off.
	MCPUserRateLimitPerMinute int
	MCPUserRateLimitPerHour   int
	// PprofEnabled mounts /debug/pprof/ on the HTTP mux when true (2026-09-26
	// perf-testing decision). Off by default since it reveals runtime
	// internals; opt in only for a local load-test session.
	PprofEnabled bool
}

func loadConfig() (config, error) {
	cfg := config{
		DatabaseURL:    os.Getenv("IAM_AUTHZ_DATABASE_URL"),
		ValkeyAddr:     os.Getenv("IAM_AUTHZ_VALKEY_ADDR"),
		ValkeyUsername: os.Getenv("IAM_AUTHZ_VALKEY_USERNAME"),
		ValkeyPassword: os.Getenv("IAM_AUTHZ_VALKEY_PASSWORD"),
		GRPCAddr:       envOrDefault("IAM_AUTHZ_GRPC_ADDR", ":9095"),
		HTTPAddr:       envOrDefault("IAM_AUTHZ_HTTP_ADDR", ":8080"),
		JWKSURL:        os.Getenv("IAM_AUTHZ_JWKS_URL"),
		JWTIssuer:      os.Getenv("IAM_AUTHZ_JWT_ISSUER"),
		JWTAudience:    os.Getenv("IAM_AUTHZ_JWT_AUDIENCE"),
	}

	var missing []string
	for name, v := range map[string]string{
		"IAM_AUTHZ_DATABASE_URL": cfg.DatabaseURL,
		"IAM_AUTHZ_VALKEY_ADDR":  cfg.ValkeyAddr,
		"IAM_AUTHZ_JWKS_URL":     cfg.JWKSURL,
		"IAM_AUTHZ_JWT_ISSUER":   cfg.JWTIssuer,
		"IAM_AUTHZ_JWT_AUDIENCE": cfg.JWTAudience,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("iam-authz: missing required env vars: %v", missing)
	}

	maxConns, err := envPositiveIntOrDefault("IAM_AUTHZ_DATABASE_MAX_CONNS", defaultDatabaseMaxConns)
	if err != nil {
		return config{}, fmt.Errorf("iam-authz: %w", err)
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	pipelineMultiplex, err := envPipelineMultiplexOrDefault("IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX", defaultValkeyPipelineMultiplex)
	if err != nil {
		return config{}, fmt.Errorf("iam-authz: %w", err)
	}
	cfg.ValkeyPipelineMultiplex = pipelineMultiplex

	cfg.MCPRateLimitPerMinute, err = envconfig.NonNegativeInt("IAM_AUTHZ_MCP_RATE_LIMIT_PER_MINUTE", defaultMCPRateLimitPerMinute)
	if err != nil {
		return config{}, fmt.Errorf("iam-authz: %w", err)
	}
	cfg.MCPRateLimitPerHour, err = envconfig.NonNegativeInt("IAM_AUTHZ_MCP_RATE_LIMIT_PER_HOUR", defaultMCPRateLimitPerHour)
	if err != nil {
		return config{}, fmt.Errorf("iam-authz: %w", err)
	}

	cfg.MCPUserRateLimitPerMinute, err = envconfig.NonNegativeInt("IAM_AUTHZ_MCP_USER_RATE_LIMIT_PER_MINUTE", defaultMCPUserRateLimitPerMinute)
	if err != nil {
		return config{}, fmt.Errorf("iam-authz: %w", err)
	}
	cfg.MCPUserRateLimitPerHour, err = envconfig.NonNegativeInt("IAM_AUTHZ_MCP_USER_RATE_LIMIT_PER_HOUR", defaultMCPUserRateLimitPerHour)
	if err != nil {
		return config{}, fmt.Errorf("iam-authz: %w", err)
	}

	pprofEnabled, err := envconfig.Bool("IAM_AUTHZ_PPROF_ENABLED", false)
	if err != nil {
		return config{}, fmt.Errorf("iam-authz: %w", err)
	}
	cfg.PprofEnabled = pprofEnabled

	return cfg, nil
}

func envOrDefault(key, def string) string {
	return envconfig.OrDefault(key, def)
}

// envPipelineMultiplexOrDefault parses key as a valkey-go
// ClientOption.PipelineMultiplex value, returning def if unset. Valid range
// is 0-8 (valkey.MaxPipelineMultiplex) - unlike envPositiveIntOrDefault, 0 is
// a valid (and this repo's default, ADR-0032) value, not an error. Mirrors
// cmd/iam-admin/config.go's identical helper.
func envPipelineMultiplexOrDefault(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 8 {
		return 0, fmt.Errorf("invalid %s %q: must be an integer between 0 and 8", key, v)
	}
	return n, nil
}

// envPositiveIntOrDefault parses key as a positive integer, returning def if
// unset. Mirrors cmd/iam-nodeagent/config.go's IAM_NODEAGENT_CACHE_SIZE
// parsing (the only prior positive-int env var in this repo).
func envPositiveIntOrDefault(key string, def int) (int, error) {
	return envconfig.PositiveInt(key, def)
}
