// Package organizationrepo implements Postgres-backed repositories for
// Organization Service's own schema (db/organization/migrations):
// organizations and organization_members. Mirrors db/projectrepo's shape
// exactly, operating on a separate database
// (organization-service-design.md 4章/6章).
package organizationrepo

import (
	"errors"

	"github.com/lon9/minerva/pkg/dbquery"
)

// querier is satisfied by *pgxpool.Pool and pgx.Tx, so repositories work
// standalone or inside a caller-managed transaction.
type querier = dbquery.Querier

// ErrNotFound is returned by Get/Delete when no row matches the given id.
var ErrNotFound = errors.New("organizationrepo: not found")
