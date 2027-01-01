package audit

import (
	"context"
	"sync"
	"time"

	"github.com/lon9/minerva/db/auditrepo"
)

const (
	defaultRetentionTTL           = 30 * time.Second
	defaultRetentionFailureTTL    = 5 * time.Second
	defaultRetentionLookupTimeout = 2 * time.Second
	defaultRetentionMaxEntries    = 10_000
)

// PolicyReader reads a Project's retention policy. *auditrepo.RetentionPolicyRepository
// satisfies it; it returns the default class for a Project with no stored policy.
type PolicyReader interface {
	Get(ctx context.Context, projectID string) (auditrepo.RetentionPolicy, error)
}

// RetentionConfig tunes RetentionResolver. Zero values take the defaults.
type RetentionConfig struct {
	// TTL is how long a policy read from the store is trusted. A policy change
	// only affects new events anyway (4.2節), so a short lag is harmless.
	TTL time.Duration
	// FailureTTL is how long a fallback answer is reused before the store is
	// asked again. It keeps a down store from being hit once per event while
	// still noticing recovery quickly.
	FailureTTL time.Duration
	// LookupTimeout bounds one store read, so a hung Postgres cannot stall the
	// ingest hot path.
	LookupTimeout time.Duration
	// MaxEntries bounds the cache (project_id comes from the sender).
	MaxEntries int
	// Pinned maps a project_id to a fixed retention_class that the policy store
	// cannot override, and that holds while the store is down. The internal
	// Project is pinned to 365d (4.3節).
	Pinned map[string]string
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// RetentionResolver decides the retention_class an event is written with
// (audit-log-design.md 4.2節). The class is part of the partition key, so it is
// fixed when the event is written; a later policy change does not move it.
type RetentionResolver struct {
	reader  PolicyReader
	metrics Metrics
	cfg     RetentionConfig

	mu    sync.Mutex
	cache map[string]retentionEntry
	// downUntil is set when a store read fails: until then every uncached
	// project falls back at once instead of paying its own lookup timeout. Without
	// it, one request naming many projects could hold a handler for minutes while
	// Postgres is down.
	downUntil time.Time
}

type retentionEntry struct {
	class    string
	fallback bool
	expires  time.Time
}

func NewRetentionResolver(reader PolicyReader, metrics Metrics, cfg RetentionConfig) *RetentionResolver {
	if cfg.TTL <= 0 {
		cfg.TTL = defaultRetentionTTL
	}
	if cfg.FailureTTL <= 0 {
		cfg.FailureTTL = defaultRetentionFailureTTL
	}
	if cfg.LookupTimeout <= 0 {
		cfg.LookupTimeout = defaultRetentionLookupTimeout
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultRetentionMaxEntries
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if metrics == nil {
		metrics = nopMetrics{}
	}
	return &RetentionResolver{reader: reader, metrics: metrics, cfg: cfg, cache: map[string]retentionEntry{}}
}

// Resolve returns the retention_class for projectID. It never fails: when the
// policy store cannot be read it returns auditrepo.DefaultRetentionClass and
// reports the fallback, because refusing to record would make audit logging
// depend on the store's availability (4.2節).
func (r *RetentionResolver) Resolve(ctx context.Context, projectID string) string {
	if class, ok := r.cfg.Pinned[projectID]; ok {
		return class
	}
	now := r.cfg.Now()

	r.mu.Lock()
	entry, ok := r.cache[projectID]
	storeDown := now.Before(r.downUntil)
	r.mu.Unlock()
	if !ok || !now.Before(entry.expires) {
		if storeDown {
			entry = retentionEntry{class: auditrepo.DefaultRetentionClass, fallback: true}
		} else {
			entry = r.lookup(ctx, projectID, now)
		}
	}
	if entry.fallback {
		r.metrics.RetentionFallback(ctx)
	}
	return entry.class
}

// lookup reads the store and caches the outcome, a fallback for the shorter
// FailureTTL.
func (r *RetentionResolver) lookup(ctx context.Context, projectID string, now time.Time) retentionEntry {
	// The lookup must not die with one caller's cancellation and cache a
	// fallback for everybody, so it only inherits the caller's values.
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.cfg.LookupTimeout)
	defer cancel()

	entry := retentionEntry{class: auditrepo.DefaultRetentionClass, fallback: true, expires: now.Add(r.cfg.FailureTTL)}
	policy, err := r.reader.Get(lookupCtx, projectID)
	failed := err != nil || policy.RetentionClass == ""
	if !failed {
		entry = retentionEntry{class: policy.RetentionClass, expires: now.Add(r.cfg.TTL)}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if failed {
		r.downUntil = now.Add(r.cfg.FailureTTL)
	}
	r.makeRoom(now)
	r.cache[projectID] = entry
	return entry
}

// makeRoom keeps the cache under MaxEntries: drop expired entries first, then
// an arbitrary one. Caller holds r.mu.
func (r *RetentionResolver) makeRoom(now time.Time) {
	if len(r.cache) < r.cfg.MaxEntries {
		return
	}
	for k, e := range r.cache {
		if !now.Before(e.expires) {
			delete(r.cache, k)
		}
	}
	for k := range r.cache {
		if len(r.cache) < r.cfg.MaxEntries {
			return
		}
		delete(r.cache, k)
	}
}

func (r *RetentionResolver) cacheSize() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.cache)
}
