package metering

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/meteringrepo"
)

type fakeDailyStore struct {
	days []time.Time
	err  error
}

func (f *fakeDailyStore) RollupDay(_ context.Context, day time.Time) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.days = append(f.days, day)
	return 1, nil
}

func newRollup(daily *fakeDailyStore, runs *fakeRunStore) *Rollup {
	return NewRollup(RollupConfig{LateWindow: lateWindow}, daily, runs)
}

func day(d int) time.Time { return time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC) }

func TestRollup_SyncRollsUpOnlyDaysThatHaveSettled(t *testing.T) {
	// Arrange
	daily, runs := &fakeDailyStore{}, newFakeRunStore()
	r := newRollup(daily, runs)
	// 10/22 02:00: 10/21 ended 02h ago, inside the 3h window; 10/20 is settled.
	now := time.Date(2026, 10, 22, 2, 0, 0, 0, time.UTC)

	// Act
	err := r.Sync(context.Background(), now, 3*24*time.Hour)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []time.Time{day(19), day(20)}, daily.days)
	run, getErr := runs.Get(context.Background(), RollupSource, day(20))
	require.NoError(t, getErr)
	require.Equal(t, meteringrepo.RunOK, run.Status)
	_, getErr = runs.Get(context.Background(), RollupSource, day(21))
	require.ErrorIs(t, getErr, meteringrepo.ErrNotFound)
}

func TestRollup_SyncRollsUpTheDayOnceTheLateWindowHasPassed(t *testing.T) {
	// Arrange
	daily, runs := &fakeDailyStore{}, newFakeRunStore()
	now := time.Date(2026, 10, 22, 3, 0, 0, 0, time.UTC)

	// Act
	err := newRollup(daily, runs).Sync(context.Background(), now, 24*time.Hour)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []time.Time{day(21)}, daily.days)
}

func TestRollup_SyncSkipsDaysAlreadyRolledUp(t *testing.T) {
	// Arrange
	daily, runs := &fakeDailyStore{}, newFakeRunStore()
	r := newRollup(daily, runs)
	now := time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC)
	require.NoError(t, r.Sync(context.Background(), now, 3*24*time.Hour))
	first := len(daily.days)

	// Act
	err := r.Sync(context.Background(), now.Add(time.Hour), 3*24*time.Hour)

	// Assert
	require.NoError(t, err)
	require.Equal(t, first, len(daily.days), "a day is rolled up once")
}

func TestRollup_SyncRecordsAFailedDayAndRetriesItNextTime(t *testing.T) {
	// Arrange
	daily, runs := &fakeDailyStore{err: errors.New("db down")}, newFakeRunStore()
	r := newRollup(daily, runs)
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

	// Act
	err := r.Sync(context.Background(), now, 24*time.Hour)
	daily.err = nil
	retryErr := r.Sync(context.Background(), now.Add(time.Hour), 24*time.Hour)

	// Assert
	require.ErrorContains(t, err, "db down")
	require.NoError(t, retryErr)
	run, getErr := runs.Get(context.Background(), RollupSource, day(21))
	require.NoError(t, getErr)
	require.Equal(t, meteringrepo.RunOK, run.Status)
	require.Equal(t, 2, run.Attempts)
}
