package authz

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/pkg/rbac"
)

const (
	// l2Timeout is far above a healthy answer (under a millisecond) and far below the client's own
	// limit of 10 seconds, which every check waited for, twice, while Valkey's node was down.
	l2Timeout = 200 * time.Millisecond
	// l2Rest is how long L2 is left alone after a failure, so that only one check in a while pays
	// l2Timeout.
	l2Rest = 5 * time.Second
)

var errL2Resting = errors.New("authz: L2 cache failed a moment ago and is left alone")

// boundedCache keeps an L2 that does not answer from holding up the checks it is there to speed up.
// Leaving it out is safe: the caller reads L3 instead, and without a Generation it writes nothing back.
type boundedCache struct {
	inner     effectivePermissionsCache
	timeout   time.Duration
	rest      time.Duration
	now       func() time.Time
	restUntil atomic.Int64 // Unix nanoseconds
}

func newBoundedCache(inner effectivePermissionsCache, timeout, rest time.Duration, now func() time.Time) *boundedCache {
	return &boundedCache{inner: inner, timeout: timeout, rest: rest, now: now}
}

func (c *boundedCache) call(ctx context.Context, fn func(context.Context) error) error {
	if c.now().UnixNano() < c.restUntil.Load() {
		return errL2Resting
	}
	bounded, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	err := fn(bounded)
	// A caller that left says nothing about the cache.
	if err != nil && ctx.Err() == nil {
		c.restUntil.Store(c.now().Add(c.rest).UnixNano())
	}
	return err
}

func (c *boundedCache) Get(ctx context.Context, projectID string, principal rbac.Principal) (e rbac.Effective, ok bool, err error) {
	err = c.call(ctx, func(ctx context.Context) error {
		var err error
		e, ok, err = c.inner.Get(ctx, projectID, principal)
		return err
	})
	return e, ok, err
}

func (c *boundedCache) Set(ctx context.Context, projectID string, principal rbac.Principal, e rbac.Effective, gen cache.Generation) error {
	return c.call(ctx, func(ctx context.Context) error { return c.inner.Set(ctx, projectID, principal, e, gen) })
}

func (c *boundedCache) Generation(ctx context.Context, projectID string) (gen cache.Generation, err error) {
	err = c.call(ctx, func(ctx context.Context) error {
		var err error
		gen, err = c.inner.Generation(ctx, projectID)
		return err
	})
	return gen, err
}
