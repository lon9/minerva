package notification

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

func TestMemoize_ResolvesOnceForConcurrentEventsOfOneProject(t *testing.T) {
	// Arrange: the worker fans a batch out four events at a time.
	ctx := withResolutionMemo(context.Background())
	var calls atomic.Int32
	release := make(chan struct{})
	resolve := func() ([]string, error) {
		calls.Add(1)
		<-release
		return []string{"u"}, nil
	}

	// Act
	var wg sync.WaitGroup
	got := make([][]string, 4)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _ = memoize(ctx, [2]string{"p", "build"}, resolve)
		}()
	}
	close(release)
	wg.Wait()

	// Assert
	if calls.Load() != 1 {
		t.Errorf("resolutions = %d, want 1", calls.Load())
	}
	for _, r := range got {
		if len(r) != 1 || r[0] != "u" {
			t.Errorf("recipients = %v", r)
		}
	}
}
