// Package dbconfig builds the pgxpool.Config every cmd/*/main.go needs to
// open its Postgres pool: parsed from a DSN, capped at a max connection
// count, and wired with otelpgx's tracer so pool queries produce spans.
package dbconfig

import (
	"fmt"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPoolConfig parses databaseURL and returns a pgxpool.Config with
// otelpgx.NewTracer() wired onto ConnConfig.Tracer. maxConns overrides the
// pool's max connection count unless it is 0, in which case the value
// pgxpool.ParseConfig itself derives is left untouched (some services have
// no per-service max-conns setting to plumb through).
//
// errPrefix is prepended to a parse error so it can be traced back to its
// caller; databaseURL is never included in the returned error, since it may
// carry a password.
func NewPoolConfig(databaseURL string, maxConns int32, errPrefix string) (*pgxpool.Config, error) {
	poolCfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("%s: parse postgres config: %w", errPrefix, err)
	}
	if maxConns != 0 {
		poolCfg.MaxConns = maxConns
	}
	poolCfg.ConnConfig.Tracer = otelpgx.NewTracer()
	return poolCfg, nil
}
