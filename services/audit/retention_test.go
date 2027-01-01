package audit

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditrepo"
)

// fakePolicyReader serves policies from a map and counts lookups. When err is
// set every lookup fails, like an unreachable Postgres.
type fakePolicyReader struct {
	mu       sync.Mutex
	policies map[string]string
	err      error
	block    <-chan struct{}
	calls    int
}

func (f *fakePolicyReader) Get(ctx context.Context, projectID string) (auditrepo.RetentionPolicy, error) {
	f.mu.Lock()
	f.calls++
	class, err, block := f.policies[projectID], f.err, f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return auditrepo.RetentionPolicy{}, ctx.Err()
		}
	}
	if err != nil {
		return auditrepo.RetentionPolicy{}, err
	}
	if class == "" {
		class = auditrepo.DefaultRetentionClass
	}
	return auditrepo.RetentionPolicy{ProjectID: projectID, RetentionClass: class}, nil
}

func (f *fakePolicyReader) set(projectID, class string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.policies[projectID] = class
}

func (f *fakePolicyReader) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakePolicyReader) lookups() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// fakeClock is a manually advanced clock.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newTestResolver(reader PolicyReader, m Metrics, cfg RetentionConfig) (*RetentionResolver, *fakeClock) {
	clock := &fakeClock{now: validationNow}
	cfg.Now = clock.Now
	return NewRetentionResolver(reader, m, cfg), clock
}

func defaultRetentionConfig() RetentionConfig {
	return RetentionConfig{TTL: time.Minute, FailureTTL: 5 * time.Second, LookupTimeout: time.Second}
}

func TestResolveReturnsTheProjectsPolicy(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{"proj-1": "365d"}}
	metrics := &fakeMetrics{}
	r, _ := newTestResolver(reader, metrics, defaultRetentionConfig())

	// Act
	got := r.Resolve(context.Background(), "proj-1")

	// Assert
	if got != "365d" {
		t.Errorf("Resolve() = %q, want %q", got, "365d")
	}
	if n := metrics.fallbacks(); n != 0 {
		t.Errorf("fallback count = %d, want 0", n)
	}
}

func TestResolveCachesWithinTheTTL(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{"proj-1": "30d"}}
	r, clock := newTestResolver(reader, &fakeMetrics{}, defaultRetentionConfig())
	r.Resolve(context.Background(), "proj-1")

	// Act
	clock.Advance(59 * time.Second)
	got := r.Resolve(context.Background(), "proj-1")

	// Assert
	if got != "30d" || reader.lookups() != 1 {
		t.Errorf("Resolve() = %q after %d lookups, want %q after 1 (cached)", got, reader.lookups(), "30d")
	}
}

func TestResolvePicksUpAPolicyChangeAfterTheTTL(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{"proj-1": "30d"}}
	r, clock := newTestResolver(reader, &fakeMetrics{}, defaultRetentionConfig())
	r.Resolve(context.Background(), "proj-1")
	reader.set("proj-1", "365d")

	// Act
	clock.Advance(time.Minute + time.Second)
	got := r.Resolve(context.Background(), "proj-1")

	// Assert
	if got != "365d" {
		t.Errorf("Resolve() = %q after the TTL, want the updated %q", got, "365d")
	}
}

// audit-log-design.md 4.2節: recording must not depend on the policy store, so
// an unreadable store yields the default class rather than a rejection.
func TestResolveFallsBackToTheDefaultWhenThePolicyStoreFails(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{"proj-1": "365d"}, err: errors.New("connection refused")}
	metrics := &fakeMetrics{}
	r, _ := newTestResolver(reader, metrics, defaultRetentionConfig())

	// Act
	got := r.Resolve(context.Background(), "proj-1")

	// Assert
	if got != auditrepo.DefaultRetentionClass {
		t.Errorf("Resolve() = %q, want the default %q", got, auditrepo.DefaultRetentionClass)
	}
	if n := metrics.fallbacks(); n != 1 {
		t.Errorf("fallback count = %d, want 1", n)
	}
}

func TestResolveFallbackIsBriefAndRecoversWhenTheStoreReturns(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{"proj-1": "365d"}, err: errors.New("down")}
	r, clock := newTestResolver(reader, &fakeMetrics{}, defaultRetentionConfig())
	r.Resolve(context.Background(), "proj-1")
	reader.fail(nil)

	// Act
	within := r.Resolve(context.Background(), "proj-1")
	clock.Advance(6 * time.Second) // past FailureTTL, far below TTL
	after := r.Resolve(context.Background(), "proj-1")

	// Assert
	if within != auditrepo.DefaultRetentionClass {
		t.Errorf("within FailureTTL: Resolve() = %q, want the cached fallback", within)
	}
	if after != "365d" {
		t.Errorf("after FailureTTL: Resolve() = %q, want the recovered %q", after, "365d")
	}
}

func TestResolveDoesNotHammerADownStore(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{}, err: errors.New("down")}
	r, _ := newTestResolver(reader, &fakeMetrics{}, defaultRetentionConfig())

	// Act
	for range 100 {
		r.Resolve(context.Background(), "proj-1")
	}

	// Assert
	if n := reader.lookups(); n != 1 {
		t.Errorf("lookups = %d for 100 resolves within FailureTTL, want 1", n)
	}
}

func TestResolveBoundsAHungLookup(t *testing.T) {
	// Arrange: the store never answers; only the lookup timeout can end the call.
	reader := &fakePolicyReader{policies: map[string]string{}, block: make(chan struct{})}
	metrics := &fakeMetrics{}
	cfg := defaultRetentionConfig()
	cfg.LookupTimeout = 20 * time.Millisecond
	r, _ := newTestResolver(reader, metrics, cfg)

	// Act
	start := time.Now()
	got := r.Resolve(context.Background(), "proj-1")

	// Assert
	if got != auditrepo.DefaultRetentionClass {
		t.Errorf("Resolve() = %q, want the default %q", got, auditrepo.DefaultRetentionClass)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("Resolve() took %s, want it bounded by the lookup timeout", elapsed)
	}
	if n := metrics.fallbacks(); n != 1 {
		t.Errorf("fallback count = %d, want 1", n)
	}
}

// The internal Project's events are pinned to the longest class (4.3節). The
// pin must hold even while the policy store is down, or platform events would
// be written into a 90d partition.
func TestResolveHonoursPinnedProjectsWithoutTheStore(t *testing.T) {
	// Arrange
	const internal = "00000000-0000-0000-0000-000000000000"
	reader := &fakePolicyReader{policies: map[string]string{internal: "30d"}, err: errors.New("down")}
	metrics := &fakeMetrics{}
	cfg := defaultRetentionConfig()
	cfg.Pinned = map[string]string{internal: "365d"}
	r, _ := newTestResolver(reader, metrics, cfg)

	// Act
	got := r.Resolve(context.Background(), internal)

	// Assert
	if got != "365d" {
		t.Errorf("Resolve() = %q, want the pinned %q", got, "365d")
	}
	if reader.lookups() != 0 || metrics.fallbacks() != 0 {
		t.Errorf("lookups=%d fallbacks=%d, want 0 and 0: a pinned project never consults the store", reader.lookups(), metrics.fallbacks())
	}
}

func TestResolveCachesEachProjectSeparately(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{"a": "30d", "b": "365d"}}
	r, _ := newTestResolver(reader, &fakeMetrics{}, defaultRetentionConfig())

	// Act
	a, b := r.Resolve(context.Background(), "a"), r.Resolve(context.Background(), "b")

	// Assert
	if a != "30d" || b != "365d" {
		t.Errorf("Resolve() = (%q, %q), want (30d, 365d)", a, b)
	}
}

func TestResolveCacheStaysBounded(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{}}
	cfg := defaultRetentionConfig()
	cfg.MaxEntries = 10
	r, _ := newTestResolver(reader, &fakeMetrics{}, cfg)

	// Act
	for i := range 100 {
		r.Resolve(context.Background(), "proj-"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}

	// Assert
	if n := r.cacheSize(); n > 10 {
		t.Errorf("cache holds %d entries, want at most 10", n)
	}
}

// One failed lookup means the store is down for everyone: the other projects
// in the same request (or the next ones) must fall back at once instead of each
// waiting out its own timeout, or one request naming many projects would hold a
// handler for minutes.
func TestResolveTreatsAFailedLookupAsAStoreOutageForOtherProjects(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{}, err: errors.New("down")}
	metrics := &fakeMetrics{}
	r, clock := newTestResolver(reader, metrics, defaultRetentionConfig())

	// Act
	for i := range 50 {
		if got := r.Resolve(context.Background(), fmt.Sprintf("proj-%d", i)); got != auditrepo.DefaultRetentionClass {
			t.Fatalf("Resolve(proj-%d) = %q, want the default", i, got)
		}
	}

	// Assert
	if n := reader.lookups(); n != 1 {
		t.Errorf("lookups = %d for 50 distinct projects during an outage, want 1", n)
	}
	if n := metrics.fallbacks(); n != 50 {
		t.Errorf("fallback count = %d, want 50 (each resolution is counted)", n)
	}

	// The store comes back: after the outage window the next new project reads it.
	reader.set("proj-new", "365d")
	reader.fail(nil)
	clock.Advance(6 * time.Second)
	if got := r.Resolve(context.Background(), "proj-new"); got != "365d" {
		t.Errorf("Resolve() after recovery = %q, want %q", got, "365d")
	}
}

func TestResolveWithAHungStoreStallsOnlyOnceAcrossProjects(t *testing.T) {
	// Arrange
	reader := &fakePolicyReader{policies: map[string]string{}, block: make(chan struct{})}
	cfg := defaultRetentionConfig()
	cfg.LookupTimeout = 50 * time.Millisecond
	r, _ := newTestResolver(reader, &fakeMetrics{}, cfg)

	// Act
	start := time.Now()
	for i := range 50 {
		r.Resolve(context.Background(), fmt.Sprintf("proj-%d", i))
	}

	// Assert: serial timeouts would take 50 x 50ms = 2.5s.
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("50 resolutions took %s against a hung store, want about one lookup timeout", elapsed)
	}
}
