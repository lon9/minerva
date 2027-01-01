package trigger_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	fntrigger "github.com/lon9/minerva/services/function/trigger"
)

type fakeStarts struct {
	mu      sync.Mutex
	started []fntrigger.Spec
	live    map[string]int
	fn      func(ctx context.Context, s fntrigger.Spec, attempt int) error
	count   map[string]int
}

func newFakeStarts() *fakeStarts {
	return &fakeStarts{live: map[string]int{}, count: map[string]int{}}
}

func (f *fakeStarts) start(ctx context.Context, s fntrigger.Spec) error {
	f.mu.Lock()
	f.started = append(f.started, s)
	f.live[s.Key.String()]++
	f.count[s.Key.String()]++
	attempt := f.count[s.Key.String()]
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.live[s.Key.String()]--; f.mu.Unlock() }()
	if f.fn != nil {
		return f.fn(ctx, s, attempt)
	}
	<-ctx.Done()
	return nil
}

func (f *fakeStarts) liveCount(k fntrigger.Key) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live[k.String()]
}

func (f *fakeStarts) startedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

func spec(trigger, topic string) fntrigger.Spec {
	return fntrigger.Spec{
		Key:          fntrigger.Key{Namespace: "env-1", Function: "fn-1", Trigger: trigger},
		ProjectID:    "p1",
		Topic:        topic,
		Subscription: "sub",
		Path:         "/",
		BatchSize:    1,
	}
}

func TestManager_syncStartsNewStopsRemovedAndRestartsChanged(t *testing.T) {
	// Arrange
	f := newFakeStarts()
	m := fntrigger.NewManager(f.start, 10*time.Millisecond)
	defer m.Stop()
	a, b := spec("a", "orders"), spec("b", "orders")

	// Act / Assert: both start
	m.Sync([]fntrigger.Spec{a, b})
	require.Eventually(t, func() bool { return f.liveCount(a.Key) == 1 && f.liveCount(b.Key) == 1 }, 2*time.Second, 5*time.Millisecond)

	// unchanged sync does not restart
	m.Sync([]fntrigger.Spec{a, b})
	time.Sleep(50 * time.Millisecond)
	require.Equal(t, 2, f.startedCount())

	// removed one stops, changed one restarts
	a2 := a
	a2.Topic = "payments"
	m.Sync([]fntrigger.Spec{a2})
	require.Eventually(t, func() bool { return f.liveCount(b.Key) == 0 && f.liveCount(a.Key) == 1 && f.startedCount() == 3 }, 2*time.Second, 5*time.Millisecond)
	require.Equal(t, "payments", f.started[2].Topic)
}

func TestManager_retriesAfterAFailure(t *testing.T) {
	// Arrange
	f := newFakeStarts()
	f.fn = func(ctx context.Context, _ fntrigger.Spec, attempt int) error {
		if attempt == 1 {
			return errors.New("credentials unavailable")
		}
		<-ctx.Done()
		return nil
	}
	m := fntrigger.NewManager(f.start, 10*time.Millisecond)
	defer m.Stop()

	// Act
	m.Sync([]fntrigger.Spec{spec("a", "orders")})

	// Assert
	require.Eventually(t, func() bool { return f.startedCount() == 2 }, 2*time.Second, 5*time.Millisecond)
}

func TestManager_retriesWhenTheConsumerIsGoneSoARecreatedSubscriptionIsPickedUp(t *testing.T) {
	// Arrange
	f := newFakeStarts()
	var gone atomic.Bool
	gone.Store(true)
	f.fn = func(ctx context.Context, _ fntrigger.Spec, _ int) error {
		if gone.Load() {
			return fntrigger.ErrConsumerGone
		}
		<-ctx.Done()
		return nil
	}
	m := fntrigger.NewManager(f.start, 10*time.Millisecond)
	defer m.Stop()

	// Act: the subscription is gone, then recreated under the same name
	m.Sync([]fntrigger.Spec{spec("a", "orders")})
	require.Eventually(t, func() bool { return f.startedCount() >= 2 }, 2*time.Second, 5*time.Millisecond)
	gone.Store(false)

	// Assert: the next retry succeeds and keeps running (no further restarts)
	require.Eventually(t, func() bool {
		n := f.startedCount()
		time.Sleep(50 * time.Millisecond)
		return n == f.startedCount()
	}, 2*time.Second, 5*time.Millisecond)
}
