package usagesource

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestForEachClusterReturnsErrorsInIDOrder(t *testing.T) {
	// Arrange
	boom := errors.New("boom")
	ids := []string{"b", "a", "c"}

	// Act
	got := ForEachCluster(context.Background(), ids, time.Second, 0, func(_ context.Context, id string) error {
		if id == "a" {
			return boom
		}
		return nil
	})

	// Assert
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	if got[0].ClusterID != "a" || !errors.Is(got[0].Err, boom) {
		t.Errorf("first = %+v, want a/boom", got[0])
	}
	if got[1].Err != nil || got[2].Err != nil {
		t.Errorf("b and c must succeed: %+v", got)
	}
}

func TestForEachClusterBoundsConcurrency(t *testing.T) {
	// Arrange
	var running, peak atomic.Int32
	ids := []string{"a", "b", "c", "d", "e", "f"}

	// Act
	ForEachCluster(context.Background(), ids, time.Second, 2, func(context.Context, string) error {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		return nil
	})

	// Assert
	if peak.Load() > 2 {
		t.Errorf("peak concurrency = %d, want <= 2", peak.Load())
	}
}

func TestForEachClusterTimesOutOneClusterWithoutStoppingOthers(t *testing.T) {
	// Arrange
	ids := []string{"slow", "fast"}

	// Act
	start := time.Now()
	got := ForEachCluster(context.Background(), ids, 50*time.Millisecond, 0, func(ctx context.Context, id string) error {
		if id == "slow" {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})

	// Assert
	if time.Since(start) > time.Second {
		t.Fatalf("took %s, the slow cluster was not cut off", time.Since(start))
	}
	if got[0].ClusterID != "fast" || got[0].Err != nil {
		t.Errorf("fast = %+v", got[0])
	}
	if got[1].ClusterID != "slow" || !errors.Is(got[1].Err, context.DeadlineExceeded) {
		t.Errorf("slow = %+v, want deadline exceeded", got[1])
	}
}
