// Package meteringrepo implements the Postgres-backed repositories for
// Metering Service's own schema (db/metering/migrations): usage_hourly,
// usage_daily, usage_samples and collector_runs.
package meteringrepo

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
)

// ErrNotFound is returned when no row matches the given key.
var ErrNotFound = errors.New("meteringrepo: not found")

// quantityText renders a nullable quantity as the text a `$n::numeric`
// parameter takes, keeping full precision (byte-seconds exceed float64's
// exact range within a month). nil stays SQL NULL.
func quantityText(q *decimal.Decimal) *string {
	if q == nil {
		return nil
	}
	s := q.String()
	return &s
}

// parseQuantity is the inverse of quantityText for a `quantity::text` column.
func parseQuantity(s *string) (*decimal.Decimal, error) {
	if s == nil {
		return nil, nil
	}
	d, err := decimal.NewFromString(*s)
	if err != nil {
		return nil, fmt.Errorf("meteringrepo: parse quantity %q: %w", *s, err)
	}
	return &d, nil
}
