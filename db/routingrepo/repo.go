// Package routingrepo implements the Postgres-backed repository for Routing
// Service's own schema (db/routing/migrations): custom_domains.
package routingrepo

import "errors"

var (
	// ErrNotFound is returned when no row matches the given id.
	ErrNotFound = errors.New("routingrepo: not found")
	// ErrHostnameHeld is returned by Provision when another domain holds the
	// hostname and still proves ownership (ADR-0104 4.).
	ErrHostnameHeld = errors.New("routingrepo: hostname is held by another domain")
	// ErrHolderChanged is returned by Provision when the hostname's holder is no
	// longer the one the caller observed; the caller re-observes and retries.
	ErrHolderChanged = errors.New("routingrepo: hostname holder changed")
	// ErrInvalidState is returned when a transition is attempted from a state
	// that does not allow it.
	ErrInvalidState = errors.New("routingrepo: invalid state for this operation")
)
