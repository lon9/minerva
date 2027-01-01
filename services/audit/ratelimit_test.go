package audit

import (
	"fmt"
	"testing"
	"time"
)

func newTestLimiter(cfg RateLimitConfig) (*RateLimiter, *fakeClock) {
	clock := &fakeClock{now: validationNow}
	cfg.Now = clock.Now
	return NewRateLimiter(cfg), clock
}

func TestRateLimiterAllowsUpToTheBurst(t *testing.T) {
	// Arrange
	l, _ := newTestLimiter(RateLimitConfig{EventsPerSecond: 10, Burst: 20})

	// Act
	first := l.Allow("iam-admin", 20)
	second := l.Allow("iam-admin", 1)

	// Assert
	if !first {
		t.Error("Allow(20) = false, want true within the burst")
	}
	if second {
		t.Error("Allow(1) after the burst = true, want false")
	}
}

func TestRateLimiterRefillsOverTime(t *testing.T) {
	// Arrange
	l, clock := newTestLimiter(RateLimitConfig{EventsPerSecond: 10, Burst: 20})
	l.Allow("iam-admin", 20)

	// Act
	clock.Advance(time.Second) // refills 10 events

	// Assert
	if !l.Allow("iam-admin", 10) {
		t.Error("Allow(10) after 1s = false, want true (10 events/s refilled)")
	}
	if l.Allow("iam-admin", 1) {
		t.Error("Allow(1) after using the refill = true, want false")
	}
}

// One source_service's runaway must not eat another's capacity (6章).
func TestRateLimiterIsolatesSources(t *testing.T) {
	// Arrange
	l, _ := newTestLimiter(RateLimitConfig{EventsPerSecond: 10, Burst: 10})
	l.Allow("noisy", 10)

	// Act
	noisyAgain := l.Allow("noisy", 1)
	other := l.Allow("project-admin", 10)

	// Assert
	if noisyAgain {
		t.Error("noisy source was allowed past its limit")
	}
	if !other {
		t.Error("project-admin was refused because another source exhausted its own budget")
	}
}

func TestRateLimiterZeroRateDisablesLimiting(t *testing.T) {
	// Arrange
	l, _ := newTestLimiter(RateLimitConfig{})

	// Act / Assert
	if !l.Allow("iam-admin", 1_000_000) {
		t.Error("Allow() = false with no configured rate, want true (limiting disabled)")
	}
}

func TestRateLimiterRefusesARequestLargerThanTheBurst(t *testing.T) {
	// Arrange
	l, _ := newTestLimiter(RateLimitConfig{EventsPerSecond: 10, Burst: 20})

	// Act / Assert
	if l.Allow("iam-admin", 21) {
		t.Error("Allow(21) with burst 20 = true, want false: it can never fit")
	}
}

// source_service is unauthenticated until Phase 6, so the number of tracked
// sources is bounded; the overflow shares one bucket instead of growing memory.
func TestRateLimiterBoundsTheNumberOfTrackedSources(t *testing.T) {
	// Arrange
	l, _ := newTestLimiter(RateLimitConfig{EventsPerSecond: 1, Burst: 1, MaxSources: 4})

	// Act
	for i := range 100 {
		l.Allow(fmt.Sprintf("svc-%d", i), 1)
	}

	// Assert
	if n := l.tracked(); n > 5 { // 4 named sources + the shared overflow bucket
		t.Errorf("tracking %d sources, want at most 5", n)
	}
}
