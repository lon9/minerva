package auditch

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Open connects to ClickHouse using a clickhouse:// DSN (AUDIT_CLICKHOUSE_DSN
// and its PRUNE/MIGRATE variants) and verifies the server answers. settings
// are applied as defaults to every statement on the connection, on top of any
// carried by the DSN — the writer uses this to pin insert_quorum
// (AUDIT_WRITER_INSERT_QUORUM, audit-log-design.md 7章).
//
// Errors never include the DSN, which carries the password.
func Open(ctx context.Context, dsn string, settings clickhouse.Settings) (driver.Conn, error) {
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		// The parse error can echo the DSN, so it is deliberately dropped.
		return nil, errors.New("auditch: invalid ClickHouse DSN")
	}
	if len(settings) > 0 {
		merged := make(clickhouse.Settings, len(opts.Settings)+len(settings))
		maps.Copy(merged, opts.Settings)
		maps.Copy(merged, settings)
		opts.Settings = merged
	}

	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("auditch: open ClickHouse connection: %w", err)
	}
	if err := conn.Ping(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("auditch: ping ClickHouse at %v: %w", opts.Addr, err)
	}
	return conn, nil
}
