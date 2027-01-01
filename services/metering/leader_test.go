package metering

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeLock behaves like the Postgres advisory lock: one holder at a time, and
// the lock is free again as soon as the holder's session dies.
type fakeLock struct {
	mu     sync.Mutex
	holder *fakeLease
}

type fakeLease struct {
	lock *fakeLock
	dead atomic.Bool
}

func (l *fakeLock) TryAcquire(context.Context) (Lease, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holder != nil && !l.holder.dead.Load() {
		return nil, false, nil
	}
	l.holder = &fakeLease{lock: l}
	return l.holder, true, nil
}

func (l *fakeLease) Alive(context.Context) bool { return !l.dead.Load() }

func (l *fakeLease) Release() {
	l.lock.mu.Lock()
	defer l.lock.mu.Unlock()
	if l.lock.holder == l {
		l.lock.holder = nil
	}
}

// startReplica runs RunLeader until the returned stop is called and counts its work.
func startReplica(t *testing.T, lock LeaderLocker) (worked *atomic.Int64, stop func()) {
	t.Helper()
	worked = new(atomic.Int64)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunLeader(ctx, lock, 5*time.Millisecond, func(context.Context) error {
			worked.Add(1)
			return nil
		}, func(error) {})
	}()
	return worked, func() { cancel(); <-done }
}

func TestRunLeader_OnlyOneReplicaDoesTheWork(t *testing.T) {
	// Arrange
	lock := &fakeLock{}
	a, stopA := startReplica(t, lock)
	defer stopA()
	require.Eventually(t, func() bool { return a.Load() > 0 }, 2*time.Second, time.Millisecond)

	// Act: a second replica starts while the first leads.
	b, stopB := startReplica(t, lock)
	defer stopB()
	time.Sleep(100 * time.Millisecond)

	// Assert
	require.Zero(t, b.Load(), "a follower must not run the work")
}

func TestRunLeader_AFollowerTakesOverWhenTheLeaderStops(t *testing.T) {
	// Arrange
	lock := &fakeLock{}
	a, stopA := startReplica(t, lock)
	require.Eventually(t, func() bool { return a.Load() > 0 }, 2*time.Second, time.Millisecond)
	b, stopB := startReplica(t, lock)
	defer stopB()

	// Act
	stopA()

	// Assert
	require.Eventually(t, func() bool { return b.Load() > 0 }, 2*time.Second, time.Millisecond)
}

func TestRunLeader_ALeaderWhoseSessionDiedStopsWorkingAndAFollowerTakesOver(t *testing.T) {
	// Arrange
	lock := &fakeLock{}
	a, stopA := startReplica(t, lock)
	defer stopA()
	require.Eventually(t, func() bool { return a.Load() > 0 }, 2*time.Second, time.Millisecond)
	b, stopB := startReplica(t, lock)
	defer stopB()

	// Act: the leader's connection dies without it calling Release.
	lock.mu.Lock()
	lock.holder.dead.Store(true)
	lock.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	frozen := a.Load()

	// Assert
	require.Eventually(t, func() bool { return b.Load() > 0 }, 2*time.Second, time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	require.Equal(t, frozen, a.Load(), "the old leader must stop once its lease is gone")
}

func TestRunLeader_KeepsLeadingAfterTheWorkFails(t *testing.T) {
	// Arrange
	lock := &fakeLock{}
	var calls, reported atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	// Act
	go func() {
		defer close(done)
		RunLeader(ctx, lock, time.Millisecond, func(context.Context) error {
			calls.Add(1)
			return context.DeadlineExceeded
		}, func(error) { reported.Add(1) })
	}()

	// Assert
	require.Eventually(t, func() bool { return calls.Load() >= 3 }, 2*time.Second, time.Millisecond)
	cancel()
	<-done
	require.GreaterOrEqual(t, reported.Load(), int64(3))
}
