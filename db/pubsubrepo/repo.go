// Package pubsubrepo implements the Postgres-backed repositories for PubSub
// Service's own schema (db/pubsub/migrations): pubsub_accounts, pubsub_topics,
// pubsub_subscriptions and pubsub_credential_revocations.
package pubsubrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound is returned when no live row matches. A DELETED row counts as
	// not found.
	ErrNotFound = errors.New("pubsubrepo: not found")
	// ErrNameTaken is returned when a live Topic (per Project) or Subscription
	// (per Topic) already uses the name.
	ErrNameTaken = errors.New("pubsubrepo: name is already taken")
	// ErrTopicNotActive is returned when a Subscription is created on a Topic
	// that is not ACTIVE yet (or is being deleted).
	ErrTopicNotActive = errors.New("pubsubrepo: topic is not active")
	// ErrNotActive is returned when an Update targets a Topic or Subscription that
	// is being deleted.
	ErrNotActive = errors.New("pubsubrepo: resource is not active")
	// ErrStale is returned when an Update's expected updated_at is no longer the
	// row's, that is, someone changed it since it was read (etag mismatch).
	ErrStale = errors.New("pubsubrepo: resource was modified since it was read")
	// ErrStorageExceeded is returned when a Topic write would take the sum of the
	// Project's max_bytes over the caller's cap.
	ErrStorageExceeded = errors.New("pubsubrepo: project storage total exceeded")
)

const (
	// uniqueViolation is the SQLSTATE of a unique_violation.
	uniqueViolation = "23505"

	stateActive   = "ACTIVE"
	stateDeleting = "DELETING"
)

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation
}

// notFoundOr maps pgx.ErrNoRows to ErrNotFound and wraps any other error.
func notFoundOr(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("pubsubrepo: %s: %w", what, err)
}

// nextPageToken is the last row's id when the page is full, else empty.
func nextPageToken(pageSize, n int, lastID func() string) string {
	if pageSize > 0 && n == pageSize {
		return lastID()
	}
	return ""
}

const (
	// FailureBackoffBase is the retry delay after the first failed convergence;
	// each further consecutive failure doubles it up to FailureBackoffMax.
	FailureBackoffBase = 5 * time.Second
	// FailureBackoffMax caps the retry delay.
	FailureBackoffMax = 5 * time.Minute
)

// leaseDue returns up to limit non-DELETED rows of table whose next_attempt_at
// has passed and pushes their next_attempt_at forward by lease, so concurrent
// workers (and replicas) never receive the same row. A worker that dies simply
// lets the lease run out and the row is picked up again.
func leaseDue[T any](ctx context.Context, pool *pgxpool.Pool, table, columns string, limit int, lease time.Duration, scan func(pgx.Row) (T, error)) ([]T, error) {
	rows, err := pool.Query(ctx,
		`UPDATE `+table+` SET next_attempt_at = now() + make_interval(secs => $2)
		 WHERE id IN (
		   SELECT id FROM `+table+`
		   WHERE state <> 'DELETED' AND next_attempt_at <= now()
		   ORDER BY next_attempt_at LIMIT $1
		   FOR UPDATE SKIP LOCKED)
		 RETURNING `+columns,
		limit, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("pubsubrepo: lease due %s: %w", table, err)
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("pubsubrepo: scan %s: %w", table, err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pubsubrepo: lease due %s: %w", table, err)
	}
	return out, nil
}

// converged records that the row, observed in state observed, now matches NATS:
// PENDING becomes ACTIVE, DELETING becomes DELETED, ACTIVE stays. It reports
// false when the row is no longer in the observed state (for example deleted
// while it was being reconciled), leaving it for the next pass.
func converged(ctx context.Context, pool *pgxpool.Pool, table, id, observed string, resync time.Duration) (bool, error) {
	tag, err := pool.Exec(ctx,
		`UPDATE `+table+` SET
		   state = CASE state WHEN 'PENDING' THEN 'ACTIVE' WHEN 'DELETING' THEN 'DELETED' ELSE state END,
		   failure_reason = '', failure_count = 0,
		   next_attempt_at = now() + make_interval(secs => $3)
		 WHERE id = $1 AND state = $2 AND state <> 'DELETED'`,
		id, observed, resync.Seconds())
	if err != nil {
		return false, fmt.Errorf("pubsubrepo: converge %s: %w", table, err)
	}
	return tag.RowsAffected() > 0, nil
}

// recordFailure stores why convergence failed and delays the next attempt
// exponentially in the number of consecutive failures.
func recordFailure(ctx context.Context, pool *pgxpool.Pool, table, keyColumn, key, reason string) error {
	tag, err := pool.Exec(ctx,
		`UPDATE `+table+` SET failure_reason = $2, failure_count = failure_count + 1,
		   next_attempt_at = now() + make_interval(secs => least($3::float8 * power(2, failure_count), $4::float8))
		 WHERE `+keyColumn+` = $1 AND state <> 'DELETED'`,
		key, reason, FailureBackoffBase.Seconds(), FailureBackoffMax.Seconds())
	if err != nil {
		return fmt.Errorf("pubsubrepo: record %s failure: %w", table, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// countByState returns the number of non-DELETED rows of table per state. The
// table name is always one of this package's constants, never caller input.
func countByState(ctx context.Context, pool *pgxpool.Pool, table string) (map[string]int, error) {
	rows, err := pool.Query(ctx,
		`SELECT state, count(*) FROM `+table+` WHERE state <> 'DELETED' GROUP BY state`)
	if err != nil {
		return nil, fmt.Errorf("pubsubrepo: count %s by state: %w", table, err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, fmt.Errorf("pubsubrepo: scan %s state count: %w", table, err)
		}
		counts[state] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pubsubrepo: count %s by state: %w", table, err)
	}
	return counts, nil
}
