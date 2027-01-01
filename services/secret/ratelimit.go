package secret

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	// DefaultAccessRate and DefaultAccessBurst bound one principal's reads on one
	// replica. SDKs cache a value for 60 seconds, so these leave room for a large
	// Deployment starting at once.
	DefaultAccessRate  = 20.0
	DefaultAccessBurst = 100

	limiterMinIdle = time.Minute
)

// Limiter is a token bucket per key, held in this process only: with several
// replicas the effective limit is that many times higher. (pkg/keyedlimit bounds
// concurrency, not rate.)
type Limiter struct {
	rate  rate.Limit
	burst int
	now   func() time.Time
	// idle is how long an unused bucket is kept: long enough to be full again,
	// so dropping it changes nothing.
	idle time.Duration

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	limiter *rate.Limiter
	used    time.Time
}

// NewLimiter allows perSecond requests per key with bursts of burst. now is
// time.Now outside tests.
func NewLimiter(perSecond float64, burst int, now func() time.Time) *Limiter {
	idle := max(limiterMinIdle, time.Duration(float64(burst)/perSecond*float64(time.Second)))
	return &Limiter{rate: rate.Limit(perSecond), burst: burst, now: now, idle: idle, buckets: map[string]*bucket{}, lastSweep: now()}
}

// Allow takes one token from key's bucket.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) >= l.idle {
		for k, b := range l.buckets {
			if now.Sub(b.used) >= l.idle {
				delete(l.buckets, k)
			}
		}
		l.lastSweep = now
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{limiter: rate.NewLimiter(l.rate, l.burst)}
		l.buckets[key] = b
	}
	b.used = now
	return b.limiter.AllowN(now, 1)
}

// Len is the number of buckets held.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
