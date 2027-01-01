package notification

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeExpiredEvents struct {
	remaining int64
	cutoffs   []time.Time
	err       error
}

func (f *fakeExpiredEvents) DeleteStoredBefore(_ context.Context, cutoff time.Time, limit int) (int64, error) {
	f.cutoffs = append(f.cutoffs, cutoff)
	if f.err != nil {
		return 0, f.err
	}
	n := min(f.remaining, int64(limit))
	f.remaining -= n
	return n, nil
}

func TestEventPruner_DeletesEveryExpiredEventInBatches(t *testing.T) {
	// Arrange
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	events := &fakeExpiredEvents{remaining: pruneBatchSize*2 + 1}
	pruner := NewEventPruner(events, 90*24*time.Hour, nil)
	pruner.now = func() time.Time { return now }

	// Act
	deleted, err := pruner.PruneOnce(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("PruneOnce: %v", err)
	}
	if deleted != pruneBatchSize*2+1 || events.remaining != 0 {
		t.Fatalf("deleted = %d, remaining = %d, want all deleted", deleted, events.remaining)
	}
	if len(events.cutoffs) != 3 {
		t.Fatalf("calls = %d, want 3", len(events.cutoffs))
	}
	if want := now.Add(-90 * 24 * time.Hour); !events.cutoffs[0].Equal(want) {
		t.Fatalf("cutoff = %v, want %v", events.cutoffs[0], want)
	}
}

func TestEventPruner_ReturnsTheDeleteError(t *testing.T) {
	// Arrange
	wantErr := errors.New("db down")
	pruner := NewEventPruner(&fakeExpiredEvents{err: wantErr}, time.Hour, nil)

	// Act
	_, err := pruner.PruneOnce(context.Background())

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want it to wrap %v", err, wantErr)
	}
}

func TestEventPruner_RunStopsWhenTheContextEnds(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pruner := NewEventPruner(&fakeExpiredEvents{}, time.Hour, nil)

	// Act
	err := pruner.Run(ctx)

	// Assert
	if err != nil {
		t.Fatalf("Run = %v, want nil on cancel", err)
	}
}
