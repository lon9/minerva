package meteringrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// leaderLockKey is the Postgres advisory lock key that makes the collector
// single-instance across metering-admin replicas (design 2).
const leaderLockKey int64 = 7800001

const leaderUnlockTimeout = 5 * time.Second

// LeaderLocker elects the replica that runs collection and roll-up. The lock is
// session-level and held on a dedicated connection, so it is released by
// Postgres when the process (or the connection) dies and another replica takes
// over on its next attempt.
type LeaderLocker struct {
	pool *pgxpool.Pool
}

// NewLeaderLocker wires a LeaderLocker.
func NewLeaderLocker(pool *pgxpool.Pool) *LeaderLocker {
	return &LeaderLocker{pool: pool}
}

// Lease is a held leader lock.
type Lease struct {
	conn *pgxpool.Conn
}

// TryAcquire takes the lock without blocking. ok=false means another replica
// leads. When ok, the returned lease must be released exactly once.
func (l *LeaderLocker) TryAcquire(ctx context.Context) (lease *Lease, ok bool, err error) {
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("meteringrepo: acquire connection for leader lock: %w", err)
	}
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, leaderLockKey).Scan(&ok); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("meteringrepo: try leader lock: %w", err)
	}
	if !ok {
		conn.Release()
		return nil, false, nil
	}
	return &Lease{conn: conn}, true, nil
}

// Alive reports whether the session holding the lock is still up. A dead
// session means Postgres has already released the lock, so the holder must stop
// leading even though it never called Release.
func (l *Lease) Alive(ctx context.Context) bool {
	return l.conn.Conn().Ping(ctx) == nil
}

// Release unlocks and returns the connection. It is safe on a dead session.
func (l *Lease) Release() {
	// The caller's ctx may already be cancelled at shutdown; unlock anyway.
	ctx, cancel := context.WithTimeout(context.Background(), leaderUnlockTimeout)
	defer cancel()
	_, _ = l.conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, leaderLockKey)
	l.conn.Release()
}
