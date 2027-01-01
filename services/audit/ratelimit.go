package audit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	defaultMaxSources = 256
	// overflowSource is the shared bucket for sources beyond MaxSources.
	overflowSource = "_other"
)

// RateLimitConfig is the per-source_service ingest limit (audit-log-design.md
// 6章). The default rate is provisional: it is to be fixed after the Phase 2
// benchmark and exposed through the Helm values.
type RateLimitConfig struct {
	// EventsPerSecond is the sustained rate per source_service. Zero or less
	// disables limiting.
	EventsPerSecond float64
	// Burst is the bucket size. A single request larger than Burst can never be
	// admitted, so it must be at least the largest request the handler accepts.
	Burst int
	// MaxSources bounds how many source_service values are tracked separately
	// (behind the auth interceptor the value is a trusted service's own name, so
	// the set is small; the bound is defense in depth). Further sources share one
	// bucket, so a sender cannot grow memory by inventing names.
	MaxSources int
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// RateLimiter is a token bucket per source_service. A source that exceeds its
// budget is refused without touching any other source's budget, so one runaway
// sender cannot drop everyone else's audit records.
type RateLimiter struct {
	cfg RateLimitConfig

	mu      sync.Mutex
	buckets map[string]*rate.Limiter
}

func NewRateLimiter(cfg RateLimitConfig) *RateLimiter {
	if cfg.MaxSources <= 0 {
		cfg.MaxSources = defaultMaxSources
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Burst <= 0 {
		cfg.Burst = max(1, int(cfg.EventsPerSecond))
	}
	return &RateLimiter{cfg: cfg, buckets: map[string]*rate.Limiter{}}
}

// Allow reports whether source may submit n more events now, consuming them if
// so. Nothing is consumed on a refusal.
func (l *RateLimiter) Allow(source string, n int) bool {
	if l.cfg.EventsPerSecond <= 0 {
		return true
	}
	return l.bucket(source).AllowN(l.cfg.Now(), n)
}

func (l *RateLimiter) bucket(source string) *rate.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.buckets[source]; ok {
		return b
	}
	if len(l.buckets) >= l.cfg.MaxSources {
		source = overflowSource
		if b, ok := l.buckets[source]; ok {
			return b
		}
	}
	b := rate.NewLimiter(rate.Limit(l.cfg.EventsPerSecond), l.cfg.Burst)
	l.buckets[source] = b
	return b
}

func (l *RateLimiter) tracked() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
