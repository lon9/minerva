// Package keyedlimit caps how many things one key (a Project ID, say) may hold
// open at once, e.g. long-lived log-follow streams.
package keyedlimit

import "sync"

// Limiter counts open slots per key.
type Limiter struct {
	max int

	mu     sync.Mutex
	active map[string]int
}

// New returns a Limiter that allows at most max concurrent slots per key.
func New(max int) *Limiter {
	return &Limiter{max: max, active: map[string]int{}}
}

// Acquire takes a slot for key. The returned release must be called once when
// the slot is no longer needed (further calls are no-ops); ok is false when the
// key is at its cap.
func (l *Limiter) Acquire(key string) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[key] >= l.max {
		return nil, false
	}
	l.active[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.active[key]--; l.active[key] <= 0 {
				delete(l.active, key)
			}
		})
	}, true
}
