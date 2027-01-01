package authz_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// missingCache is an L2 that never hits and counts epoch reads, safe for
// concurrent callers.
type missingCache struct{ epochReads atomic.Int32 }

func (c *missingCache) Get(context.Context, string, rbac.Principal) (rbac.Effective, bool, error) {
	return rbac.Effective{}, false, nil
}

func (c *missingCache) Generation(context.Context, string) (cache.Generation, error) {
	c.epochReads.Add(1)
	return cache.Generation{}, nil
}

func (c *missingCache) Set(context.Context, string, rbac.Principal, rbac.Effective, cache.Generation) error {
	return nil
}

// gatedBindings holds every L3 read until release is closed.
type gatedBindings struct {
	reads   atomic.Int32
	release chan struct{}
}

func (g *gatedBindings) ListByProject(context.Context, string) ([]rbac.RoleBinding, error) {
	g.reads.Add(1)
	<-g.release
	return nil, nil
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func newCoalescingService(l2 *missingCache, bindings *gatedBindings) *authz.Service {
	return authz.NewService(
		bindings,
		&fakeGroups{},
		&fakeRoles{},
		&fakePermissions{entries: []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}}},
		authz.WithEffectivePermissionsCache(l2),
	)
}

func TestService_CheckPermission_concurrentMissesShareOneL3Read(t *testing.T) {
	// Arrange
	const callers = 20
	l2 := &missingCache{}
	bindings := &gatedBindings{release: make(chan struct{})}
	svc := newCoalescingService(l2, bindings)
	var wg sync.WaitGroup
	errs := make(chan error, callers)

	// Act
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.CheckPermission(context.Background(), projectA, alice, "application.view")
			errs <- err
		}()
	}
	waitFor(t, "every caller to miss L2", func() bool { return l2.epochReads.Load() == callers })
	time.Sleep(20 * time.Millisecond) // let them reach the shared read
	close(bindings.release)
	wg.Wait()
	close(errs)

	// Assert
	for err := range errs {
		if err != nil {
			t.Fatalf("CheckPermission: %v", err)
		}
	}
	if got := bindings.reads.Load(); got != 1 {
		t.Fatalf("L3 reads = %d, want 1", got)
	}
}

func TestService_CheckPermission_aCancelledCallerDoesNotFailTheOthers(t *testing.T) {
	// Arrange: the first caller starts the read, the second joins it.
	l2 := &missingCache{}
	bindings := &gatedBindings{release: make(chan struct{})}
	svc := newCoalescingService(l2, bindings)
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	second := make(chan error, 1)
	go func() {
		_, err := svc.CheckPermission(ctx, projectA, alice, "application.view")
		first <- err
	}()
	waitFor(t, "the L3 read to start", func() bool { return bindings.reads.Load() == 1 })
	go func() {
		_, err := svc.CheckPermission(context.Background(), projectA, alice, "application.view")
		second <- err
	}()
	waitFor(t, "the second caller to miss L2", func() bool { return l2.epochReads.Load() == 2 })
	time.Sleep(20 * time.Millisecond)

	// Act
	cancel()
	firstErr := <-first
	close(bindings.release)

	// Assert
	if !errors.Is(firstErr, context.Canceled) {
		t.Fatalf("cancelled caller: err = %v, want context.Canceled", firstErr)
	}
	if err := <-second; err != nil {
		t.Fatalf("other caller: %v", err)
	}
}

// CF-28: the opt-in list is held in process; an InvalidateAll must reach it, or
// a decision computed with the old list is cached under the new epoch.
func TestService_CheckPermission_anInvalidateAllReloadsTheOptInServices(t *testing.T) {
	// Arrange: alice holds the storage permission; no service is opt-in yet.
	l2 := newFakeCache()
	enabled := &fakeEnabledServices{}
	optIn := &fakeOptInServices{}
	svc := enablementTestService(enabled, optIn, l2)
	ctx := context.Background()
	if allowed, err := svc.CheckPermission(ctx, projectA, alice, keyBucketsRead); err != nil || !allowed {
		t.Fatalf("before: allowed = %v, %v; want true", allowed, err)
	}

	// Act: the service becomes opt-in and the cache is invalidated, well
	// within the in-process TTL.
	optIn.services = []string{"storage"}
	delete(l2.store, fakeCacheKey(projectA, alice))
	l2.generation = cache.NewGeneration(0, 1)
	allowed, err := svc.CheckPermission(ctx, projectA, alice, keyBucketsRead)

	// Assert
	if err != nil || allowed {
		t.Fatalf("after: allowed = %v, %v; want false", allowed, err)
	}
}
