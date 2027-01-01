package audit

import (
	"context"
	"sync"
	"time"
)

// fakeMetrics records what the ingest path reports.
type fakeMetrics struct {
	mu            sync.Mutex
	accepted      map[string]int
	rejected      map[string]int // "source/reason" -> events
	rateLimited   map[string]int
	authRejected  map[string]int // reason -> calls
	fallbackCount int
	committed     int
	failedEvents  int
}

func (m *fakeMetrics) add(dst *map[string]int, key string, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if *dst == nil {
		*dst = map[string]int{}
	}
	(*dst)[key] += n
}

func (m *fakeMetrics) EventsAccepted(_ context.Context, source string, n int) {
	m.add(&m.accepted, source, n)
}

func (m *fakeMetrics) EventsRejected(_ context.Context, source, reason string, n int) {
	m.add(&m.rejected, source+"/"+reason, n)
}

func (m *fakeMetrics) RateLimited(_ context.Context, source string, n int) {
	m.add(&m.rateLimited, source, n)
}

func (m *fakeMetrics) AuthRejected(_ context.Context, reason string) {
	m.add(&m.authRejected, reason, 1)
}

func (m *fakeMetrics) authRejectedFor(reason string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.authRejected[reason]
}

func (m *fakeMetrics) RetentionFallback(context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fallbackCount++
}

func (m *fakeMetrics) BatchCommitted(_ context.Context, _ int, _ time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.committed++
}

func (m *fakeMetrics) BatchFailed(_ context.Context, events int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failedEvents += events
}

func (m *fakeMetrics) fallbacks() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.fallbackCount
}

func (m *fakeMetrics) acceptedFor(source string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.accepted[source]
}

func (m *fakeMetrics) rejectedFor(source, reason string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rejected[source+"/"+reason]
}

func (m *fakeMetrics) rateLimitedFor(source string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rateLimited[source]
}

func (m *fakeMetrics) batchesCommitted() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.committed
}

func (m *fakeMetrics) failedEventCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failedEvents
}
