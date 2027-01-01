package authz

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/pkg/rbac"
)

// hangingCache answers nothing until the caller gives up, like Valkey on a node that lost its power.
type hangingCache struct {
	calls int
	err   error // returned at once when set
	hang  bool
}

func (c *hangingCache) answer(ctx context.Context) error {
	c.calls++
	if c.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	return c.err
}

func (c *hangingCache) Get(ctx context.Context, _ string, _ rbac.Principal) (rbac.Effective, bool, error) {
	return rbac.Effective{}, false, c.answer(ctx)
}

func (c *hangingCache) Set(ctx context.Context, _ string, _ rbac.Principal, _ rbac.Effective, _ cache.Generation) error {
	return c.answer(ctx)
}

func (c *hangingCache) Generation(ctx context.Context, _ string) (cache.Generation, error) {
	return cache.Generation{}, c.answer(ctx)
}

func TestBoundedCache_GivesUpOnACacheThatDoesNotAnswerAndLeavesItAlone(t *testing.T) {
	inner := &hangingCache{hang: true}
	now := time.Now()
	c := newBoundedCache(inner, 10*time.Millisecond, 5*time.Second, func() time.Time { return now })

	start := time.Now()
	if _, _, err := c.Get(context.Background(), "p", rbac.Principal{}); err == nil {
		t.Fatal("Get() of a cache that does not answer returned no error")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Get() took %s", took)
	}
	if _, err := c.Generation(context.Background(), "p"); !errors.Is(err, errL2Resting) {
		t.Fatalf("Generation() right after the failure = %v, want errL2Resting", err)
	}
	if err := c.Set(context.Background(), "p", rbac.Principal{}, rbac.Effective{}, cache.Generation{}); !errors.Is(err, errL2Resting) {
		t.Fatalf("Set() right after the failure = %v, want errL2Resting", err)
	}
	if inner.calls != 1 {
		t.Fatalf("the cache was asked %d times, want 1", inner.calls)
	}

	inner.hang = false
	now = now.Add(5 * time.Second)
	if _, _, err := c.Get(context.Background(), "p", rbac.Principal{}); err != nil {
		t.Fatalf("Get() after the rest: %v", err)
	}
	if _, err := c.Generation(context.Background(), "p"); err != nil {
		t.Fatalf("Generation() after the rest: %v", err)
	}
}

func TestBoundedCache_ACallerThatLeftDoesNotRestTheCache(t *testing.T) {
	inner := &hangingCache{hang: true}
	c := newBoundedCache(inner, time.Minute, 5*time.Second, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.Get(ctx, "p", rbac.Principal{}); err == nil {
		t.Fatal("Get() of a canceled caller returned no error")
	}
	inner.hang = false
	if _, _, err := c.Get(context.Background(), "p", rbac.Principal{}); err != nil {
		t.Fatalf("Get() of the next caller: %v", err)
	}
}
