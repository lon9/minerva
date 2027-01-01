// Package airepo implements the Postgres-backed repositories for AI Service's
// own schema (db/ai/migrations): ai_credentials, ai_usage_daily and ai_runs.
package airepo

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrNotFound is returned when no row matches.
	ErrNotFound = errors.New("airepo: not found")
	// ErrScopeTaken is returned when the scope already has a credential (one
	// row per scope).
	ErrScopeTaken = errors.New("airepo: scope already has a credential")
	// ErrInvalid is returned when a row violates a CHECK constraint (for
	// example an operator credential with a scope id, or openai_compatible
	// without a base URL).
	ErrInvalid = errors.New("airepo: invalid credential")
)

const (
	// SQLSTATEs of the violations the repositories translate.
	uniqueViolation = "23505"
	checkViolation  = "23514"
)

// mapWriteError translates the constraint violations of a write into the
// package's sentinel errors and wraps anything else.
func mapWriteError(err error, what string) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.Code {
		case uniqueViolation:
			return ErrScopeTaken
		case checkViolation:
			return ErrInvalid
		}
	}
	return fmt.Errorf("airepo: %s: %w", what, err)
}

// notFoundOr maps pgx.ErrNoRows to ErrNotFound and wraps any other error.
func notFoundOr(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("airepo: %s: %w", what, err)
}
