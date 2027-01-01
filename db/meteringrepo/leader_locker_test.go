package meteringrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/metering/dbtest"
	"github.com/lon9/minerva/db/meteringrepo"
)

func TestLeaderLocker_OnlyOneReplicaHoldsTheLeaseAtATime(t *testing.T) {
	// Arrange: two replicas share the database.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	first, second := meteringrepo.NewLeaderLocker(pool), meteringrepo.NewLeaderLocker(pool)

	// Act
	lease, ok, err := first.TryAcquire(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	_, otherOK, otherErr := second.TryAcquire(ctx)

	// Assert
	require.NoError(t, otherErr)
	require.False(t, otherOK, "a second replica must not become leader while the first holds the lease")
	lease.Release()
}

func TestLeaderLocker_AnotherReplicaTakesOverAfterTheLeaderReleases(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	first, second := meteringrepo.NewLeaderLocker(pool), meteringrepo.NewLeaderLocker(pool)
	lease, ok, err := first.TryAcquire(ctx)
	require.NoError(t, err)
	require.True(t, ok)

	// Act
	lease.Release()
	taken, ok, err := second.TryAcquire(ctx)

	// Assert
	require.NoError(t, err)
	require.True(t, ok)
	taken.Release()
}

func TestLeaderLocker_AnotherReplicaTakesOverWhenTheLeadersSessionDies(t *testing.T) {
	// Arrange: the leader's session is terminated, as when its process dies.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	leader, other := meteringrepo.NewLeaderLocker(pool), meteringrepo.NewLeaderLocker(pool)
	lease, ok, err := leader.TryAcquire(ctx)
	require.NoError(t, err)
	require.True(t, ok)

	// Act
	_, err = pool.Exec(ctx, `
		SELECT pg_terminate_backend(pid) FROM pg_locks
		WHERE locktype = 'advisory' AND granted AND pid <> pg_backend_pid()`)
	require.NoError(t, err)

	// Assert: the lease reports it is gone, and the lock becomes free.
	require.Eventually(t, func() bool { return !lease.Alive(ctx) }, 5*time.Second, 50*time.Millisecond)
	require.Eventually(t, func() bool {
		taken, ok, err := other.TryAcquire(ctx)
		if err == nil && ok {
			taken.Release()
			return true
		}
		return false
	}, 5*time.Second, 50*time.Millisecond)
	lease.Release()
}
