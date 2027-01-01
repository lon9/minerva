package auditlog

import (
	"sync"
	"time"
)

const (
	defaultDeniedWindow = time.Minute
	defaultDeniedKeys   = 10000

	// DropAggregated labels denied events folded into an earlier identical one
	// within the aggregation window. They are not lost evidence: the first
	// event of the window already says that this actor was refused this action
	// in this scope.
	DropAggregated = "aggregated"
)

// deniedKey is what makes two denied events "the same" for aggregation: one
// actor refused the same action in the same scope (audit-log-design.md 6章).
type deniedKey struct {
	projectID string
	actorType ActorType
	actorID   string
	action    string
}

// deniedLimiter folds repeated denied events into one per window. Without it,
// any authenticated caller could write unlimited denied events into any scope
// just by being refused (a flood that also pushes legitimate success events out
// of the queue). The first denied event of a window is recorded; the rest are
// suppressed and counted. A different actor, action or scope is never merged,
// so "who was refused what, where" stays intact.
type deniedLimiter struct {
	window  time.Duration
	maxKeys int
	now     func() time.Time

	mu    sync.Mutex
	until map[deniedKey]time.Time // key -> when its window ends
}

func newDeniedLimiter(window time.Duration, maxKeys int, now func() time.Time) *deniedLimiter {
	if window <= 0 {
		return nil
	}
	if maxKeys <= 0 {
		maxKeys = defaultDeniedKeys
	}
	return &deniedLimiter{window: window, maxKeys: maxKeys, now: now, until: map[deniedKey]time.Time{}}
}

// allow reports whether e should be recorded. A nil limiter allows everything.
func (l *deniedLimiter) allow(e Event) bool {
	if l == nil || e.Outcome != OutcomeDenied {
		return true
	}
	k := deniedKey{e.ProjectID, e.ActorType, e.ActorID, e.Action}
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()
	if end, ok := l.until[k]; ok && now.Before(end) {
		return false
	}
	if len(l.until) >= l.maxKeys {
		for key, end := range l.until {
			if !now.Before(end) {
				delete(l.until, key)
			}
		}
		// Still full of live windows: pass this event through unaggregated
		// rather than refuse to remember it. Memory stays bounded, and the
		// queue's own priority rules still apply.
		if len(l.until) >= l.maxKeys {
			return true
		}
	}
	l.until[k] = now.Add(l.window)
	return true
}
