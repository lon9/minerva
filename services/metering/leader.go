package metering

import (
	"context"
	"time"
)

// Lease is a held leader lock. Alive is false once the lock's session is gone,
// at which point another replica may already lead.
type Lease interface {
	Alive(ctx context.Context) bool
	Release()
}

// LeaderLocker elects one replica to run collection (design 2). It never
// blocks: ok=false means another replica leads.
type LeaderLocker interface {
	TryAcquire(ctx context.Context) (lease Lease, ok bool, err error)
}

// RunLeader calls work every interval while this replica holds the lease, and
// otherwise tries to take the lease every interval. A leader whose lease has
// died stops working at once and competes again; a failing work call is
// reported and retried on the next tick without giving up the lease. It
// returns when ctx is done, after releasing the lease.
func RunLeader(ctx context.Context, locker LeaderLocker, interval time.Duration, work func(ctx context.Context) error, onError func(error)) {
	var lease Lease
	defer func() {
		if lease != nil {
			lease.Release()
		}
	}()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		lease = leaderStep(ctx, locker, lease, work, onError)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// leaderStep runs one tick and returns the lease to carry into the next one.
func leaderStep(ctx context.Context, locker LeaderLocker, lease Lease, work func(ctx context.Context) error, onError func(error)) Lease {
	if lease != nil && !lease.Alive(ctx) {
		lease.Release()
		return nil
	}
	if lease == nil {
		acquired, ok, err := locker.TryAcquire(ctx)
		if err != nil {
			onError(err)
			return nil
		}
		if !ok {
			return nil
		}
		lease = acquired
	}
	if err := work(ctx); err != nil {
		onError(err)
	}
	return lease
}
