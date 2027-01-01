package registry

import (
	"container/list"
	"context"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/otel/metric"
)

// DefaultDeniedDedupeWindow and DefaultDeniedDedupeCapacity bound how often one
// (principal, project, repository, actions) denial is audited (ADR-0094
// Decision 2). The capacity is the memory ceiling: the key contains a
// caller-chosen repository name.
const (
	DefaultDeniedDedupeWindow   = 60 * time.Second
	DefaultDeniedDedupeCapacity = 10000
)

// deniedDeduper admits a key at most once per window. State is in-process, so a
// restart or another replica admits the key again (accepted in ADR-0094).
type deniedDeduper struct {
	mu       sync.Mutex
	window   time.Duration
	capacity int
	now      func() time.Time
	order    *list.List // front = most recently admitted
	entries  map[string]*list.Element
}

type dedupeEntry struct {
	key      string
	admitted time.Time
}

func newDeniedDeduper(window time.Duration, capacity int, now func() time.Time) *deniedDeduper {
	if now == nil {
		now = time.Now
	}
	return &deniedDeduper{
		window: window, capacity: capacity, now: now,
		order: list.New(), entries: make(map[string]*list.Element),
	}
}

// Allow reports whether key should be recorded now.
func (d *deniedDeduper) Allow(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	if el, ok := d.entries[key]; ok {
		entry := el.Value.(*dedupeEntry)
		if now.Sub(entry.admitted) < d.window {
			return false
		}
		entry.admitted = now
		d.order.MoveToFront(el)
		return true
	}
	d.entries[key] = d.order.PushFront(&dedupeEntry{key: key, admitted: now})
	for d.order.Len() > d.capacity {
		oldest := d.order.Back()
		d.order.Remove(oldest)
		delete(d.entries, oldest.Value.(*dedupeEntry).key)
	}
	return true
}

// Len is the number of tracked keys.
func (d *deniedDeduper) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.order.Len()
}

// OTelMeterName is the instrumentation scope of the registry metrics.
const OTelMeterName = "github.com/lon9/minerva/services/registry"

// NewDeniedSuppressedCounter returns the OnDeniedSuppressed callback backed by
// the registry_audit_denied_suppressed_total counter (ADR-0094). Call it after
// observability.Init. It panics on an invalid instrument, a programming error.
func NewDeniedSuppressedCounter(meter metric.Meter) func() {
	c, err := meter.Int64Counter("registry_audit_denied_suppressed",
		metric.WithDescription("Denied token audit events dropped as repeats within the dedupe window"))
	if err != nil {
		panic(fmt.Sprintf("registry: create denied suppressed counter: %v", err))
	}
	return func() { c.Add(context.Background(), 1) }
}
