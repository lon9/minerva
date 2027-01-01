package meteringrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/metering/dbtest"
	"github.com/lon9/minerva/db/meteringrepo"
)

func TestCollectorRunRepository_RecordFailureThenSuccessKeepsOneRowAndCountsAttempts(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewCollectorRunRepository(dbtest.NewPostgres(t))
	now := time.Date(2026, 10, 22, 4, 5, 0, 0, time.UTC)

	// Act
	require.NoError(t, r.Record(ctx, "cluster:a", hour0, meteringrepo.RunFailed, "prometheus unreachable", now))
	require.NoError(t, r.Record(ctx, "cluster:a", hour0, meteringrepo.RunFailed, "still unreachable", now.Add(time.Hour)))
	require.NoError(t, r.Record(ctx, "cluster:a", hour0, meteringrepo.RunOK, "", now.Add(2*time.Hour)))
	got, err := r.Get(ctx, "cluster:a", hour0)

	// Assert
	require.NoError(t, err)
	require.Equal(t, meteringrepo.RunOK, got.Status)
	require.Equal(t, 3, got.Attempts)
	require.Empty(t, got.LastError)
}

func TestCollectorRunRepository_GetReturnsNotFoundForAnUnrecordedPeriod(t *testing.T) {
	// Arrange
	r := meteringrepo.NewCollectorRunRepository(dbtest.NewPostgres(t))

	// Act
	_, err := r.Get(context.Background(), "platform", hour0)

	// Assert
	require.ErrorIs(t, err, meteringrepo.ErrNotFound)
}

func TestCollectorRunRepository_RejectsAnUnknownStatus(t *testing.T) {
	// Arrange
	r := meteringrepo.NewCollectorRunRepository(dbtest.NewPostgres(t))

	// Act
	err := r.Record(context.Background(), "platform", hour0, "weird", "", hour0)

	// Assert
	require.Error(t, err)
}

func TestCollectorRunRepository_RecordsAPeriodClosedWithGaps(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewCollectorRunRepository(dbtest.NewPostgres(t))
	require.NoError(t, r.Record(ctx, "workloadobs", hour0, meteringrepo.RunFailed, "down", hour0))

	// Act
	require.NoError(t, r.Record(ctx, "workloadobs", hour0, meteringrepo.RunGap, "down", hour0.Add(4*time.Hour)))
	got, err := r.Get(ctx, "workloadobs", hour0)

	// Assert
	require.NoError(t, err)
	require.Equal(t, meteringrepo.RunGap, got.Status)
}

func TestCollectorRunRepository_FailedSourcesListsOnlyFailedRunsUnderThePrefixForThatPeriod(t *testing.T) {
	// Arrange
	ctx := context.Background()
	r := meteringrepo.NewCollectorRunRepository(dbtest.NewPostgres(t))
	hour := time.Date(2026, 10, 22, 3, 0, 0, 0, time.UTC)
	now := hour.Add(time.Hour)
	record := func(source string, at time.Time, status meteringrepo.RunStatus) {
		require.NoError(t, r.Record(ctx, source, at, status, "", now))
	}
	record("workloadobs/cluster:c1", hour, meteringrepo.RunFailed)
	record("workloadobs/cluster:c2", hour, meteringrepo.RunOK)
	record("workloadobs/cluster:c3", hour.Add(time.Hour), meteringrepo.RunFailed)
	record("workloadobs", hour, meteringrepo.RunFailed)
	record("build/cluster:c9", hour, meteringrepo.RunFailed)
	record("workloadobs/cluster:c%", hour, meteringrepo.RunFailed)

	// Act
	got, err := r.FailedSources(ctx, "workloadobs/cluster:", hour)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"workloadobs/cluster:c%", "workloadobs/cluster:c1"}, got)
}
