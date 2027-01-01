package dbquery_test

import (
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/pkg/dbquery"
)

// Compile-time checks that the two real implementations db/*repo packages
// use (*pgxpool.Pool, standalone; pgx.Tx, inside a caller-managed
// transaction) both satisfy Querier.
var (
	_ dbquery.Querier = (*pgxpool.Pool)(nil)
	_ dbquery.Querier = (pgx.Tx)(nil)
)
