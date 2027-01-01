package dbconfig_test

import (
	"strings"
	"testing"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/pkg/dbconfig"
)

// TestNewPoolConfig_SetsOtelPgxTracerAndMaxConns proves NewPoolConfig wires
// otelpgx.NewTracer() onto the pgxpool config's ConnConfig.Tracer and caps
// MaxConns - the shape every cmd/*/main.go's hand-rolled newPoolConfig
// shared before this package existed. Deliberately not a connection test
// since pgxpool.ParseConfig itself does not dial.
func TestNewPoolConfig_SetsOtelPgxTracerAndMaxConns(t *testing.T) {
	// Arrange
	databaseURL := "postgres://user:pass@localhost:5432/svc"

	// Act
	poolCfg, err := dbconfig.NewPoolConfig(databaseURL, 3, "svc")

	// Assert
	if err != nil {
		t.Fatalf("NewPoolConfig: %v", err)
	}
	if poolCfg.MaxConns != 3 {
		t.Fatalf("MaxConns = %d, want 3", poolCfg.MaxConns)
	}
	if _, ok := poolCfg.ConnConfig.Tracer.(*otelpgx.Tracer); !ok {
		t.Fatalf("ConnConfig.Tracer = %T, want *otelpgx.Tracer", poolCfg.ConnConfig.Tracer)
	}
}

// TestNewPoolConfig_ZeroMaxConnsLeavesTheParsedDefault proves maxConns=0 is a
// "leave it alone" sentinel rather than an override, matching
// cmd/audit-writer's original newPoolConfig, which never set MaxConns at
// all because it has no per-service max-conns setting to plumb through.
func TestNewPoolConfig_ZeroMaxConnsLeavesTheParsedDefault(t *testing.T) {
	// Arrange
	databaseURL := "postgres://user:pass@localhost:5432/svc"
	want, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("pgxpool.ParseConfig: %v", err)
	}

	// Act
	poolCfg, err := dbconfig.NewPoolConfig(databaseURL, 0, "svc")

	// Assert
	if err != nil {
		t.Fatalf("NewPoolConfig: %v", err)
	}
	if poolCfg.MaxConns != want.MaxConns {
		t.Fatalf("MaxConns = %d, want the untouched parsed default %d", poolCfg.MaxConns, want.MaxConns)
	}
}

// TestNewPoolConfig_InvalidURLReturnsErrorPrefixedButWithoutEchoingTheURL
// proves an unparsable DSN is rejected, the error names the caller
// (errPrefix) for traceability, and the DSN itself - which may carry a
// password - is never echoed back.
func TestNewPoolConfig_InvalidURLReturnsErrorPrefixedButWithoutEchoingTheURL(t *testing.T) {
	// Act
	_, err := dbconfig.NewPoolConfig("postgres://user:pgs3cret@host:notaport/db", 1, "svc")

	// Assert
	if err == nil {
		t.Fatal("NewPoolConfig: expected error for invalid database URL, got nil")
	}
	if !strings.Contains(err.Error(), "svc") {
		t.Fatalf("error = %q, want it to mention errPrefix %q", err.Error(), "svc")
	}
	if strings.Contains(err.Error(), "pgs3cret") {
		t.Fatalf("error = %q, must not echo the database URL's password", err.Error())
	}
}
