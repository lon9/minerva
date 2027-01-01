// Package projectrepo implements Postgres-backed repositories for Project
// Service's own schema (db/project/migrations): projects and environments.
// Mirrors db/repo's shape exactly, operating on a separate database
// (project-service-design.md 4章/6章).
package projectrepo

import (
	"errors"

	"github.com/lon9/minerva/pkg/dbquery"
)

// querier is satisfied by *pgxpool.Pool and pgx.Tx, so repositories work
// standalone or inside a caller-managed transaction.
type querier = dbquery.Querier

// ErrNotFound is returned by Get/Delete when no row matches the given id.
var ErrNotFound = errors.New("projectrepo: not found")

// ErrNameTaken is returned when creating or renaming an Environment to a name
// another Environment of the same Project already has, or a Project to a name
// another live Project of the same Organization already has (ADR-0130).
var ErrNameTaken = errors.New("projectrepo: name already taken")

// ErrAlreadyEnabled is returned when enabling a Service the Project has already
// enabled.
var ErrAlreadyEnabled = errors.New("projectrepo: service already enabled")

// ErrStale is returned when an update's expected updated_at is no longer the
// row's, i.e. it changed since the caller read it.
var ErrStale = errors.New("projectrepo: changed since it was read")
