package projectrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// deletionLockKey is the Postgres advisory lock key that makes the deletion
// cascade's driver loop single-instance (ADR-0074 Decision 2).
const deletionLockKey int64 = 7400001

// taskSweepLockKey makes the Task sweeper single-instance (ADR-0157), apart
// from the deletion cascade so that a slow one does not hold the other up.
const taskSweepLockKey int64 = 15700001

const deletionUnlockTimeout = 5 * time.Second

// DeletionLocker takes the cascade's session-level advisory lock on a
// dedicated connection, so it is released if the process dies.
type DeletionLocker struct {
	pool *pgxpool.Pool
	key  int64
}

func NewDeletionLocker(pool *pgxpool.Pool) *DeletionLocker {
	return &DeletionLocker{pool: pool, key: deletionLockKey}
}

// NewTaskSweepLocker is the Task sweeper's lock.
func NewTaskSweepLocker(pool *pgxpool.Pool) *DeletionLocker {
	return &DeletionLocker{pool: pool, key: taskSweepLockKey}
}

// TryLock acquires the lock without blocking. ok=false means another instance
// holds it. The returned release must be called exactly once when ok.
func (l *DeletionLocker) TryLock(ctx context.Context) (release func(), ok bool, err error) {
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("projectrepo: acquire connection for deletion lock: %w", err)
	}
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, l.key).Scan(&ok); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("projectrepo: try deletion lock: %w", err)
	}
	if !ok {
		conn.Release()
		return nil, false, nil
	}
	return func() {
		// The caller's ctx may already be cancelled at shutdown; unlock anyway.
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deletionUnlockTimeout)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, l.key)
		conn.Release()
	}, true, nil
}
