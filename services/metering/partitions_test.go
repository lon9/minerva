package metering

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakePartitionStore struct {
	ensureFrom, ensureTo time.Time
	dropCutoff           time.Time
	ensureErr, dropErr   error
}

func (f *fakePartitionStore) EnsurePartitions(_ context.Context, from, to time.Time) error {
	f.ensureFrom, f.ensureTo = from, to
	return f.ensureErr
}

func (f *fakePartitionStore) DropPartitionsBefore(_ context.Context, cutoff time.Time) (int, error) {
	f.dropCutoff = cutoff
	return 1, f.dropErr
}

func TestPartitions_MaintainCreatesThisAndNextMonthAhead(t *testing.T) {
	// Arrange
	store := &fakePartitionStore{}
	p := NewPartitions(PartitionConfig{}, store)
	now := time.Date(2026, 10, 31, 23, 30, 0, 0, time.UTC)

	// Act
	err := p.Maintain(context.Background(), now)

	// Assert
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), store.ensureFrom)
	require.Equal(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), store.ensureTo)
}

func TestPartitions_MaintainDropsOnlyBeyondTheRetention(t *testing.T) {
	// Arrange
	store := &fakePartitionStore{}
	p := NewPartitions(PartitionConfig{}, store)
	now := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)

	// Act
	err := p.Maintain(context.Background(), now)

	// Assert
	require.NoError(t, err)
	require.Equal(t, time.Date(2025, 9, 22, 0, 0, 0, 0, time.UTC), store.dropCutoff, "13 months by default")
}

func TestPartitions_MaintainDoesNotDropWhenPartitionsCouldNotBeEnsured(t *testing.T) {
	// Arrange
	store := &fakePartitionStore{ensureErr: errors.New("ddl failed")}
	p := NewPartitions(PartitionConfig{}, store)

	// Act
	err := p.Maintain(context.Background(), time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC))

	// Assert
	require.ErrorContains(t, err, "ddl failed")
	require.True(t, store.dropCutoff.IsZero())
}

func TestPartitions_MaintainReportsADropFailureAfterEnsuring(t *testing.T) {
	// Arrange
	store := &fakePartitionStore{dropErr: errors.New("drop failed")}

	// Act
	err := NewPartitions(PartitionConfig{RetentionMonths: 2}, store).Maintain(context.Background(), time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC))

	// Assert
	require.ErrorContains(t, err, "drop failed")
	require.Equal(t, time.Date(2026, 8, 22, 0, 0, 0, 0, time.UTC), store.dropCutoff)
}
