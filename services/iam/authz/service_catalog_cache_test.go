package authz_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/authz"
)

// countingPermissions is a permissionLister double that counts how many
// times List is actually invoked, so tests can prove the permission catalog
// is reloaded from Postgres at most once per TTL window rather than on
// every CheckPermission call.
type countingPermissions struct {
	mu       sync.Mutex
	entries  []rbac.CatalogEntry
	failNext bool
	err      error
	calls    int
}

func (f *countingPermissions) List(_ context.Context) ([]rbac.CatalogEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failNext {
		f.failNext = false
		return nil, f.err
	}
	return f.entries, nil
}

func (f *countingPermissions) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestService_loadCatalog_cachedAcrossRepeatedCallsWithinTTLWindow(t *testing.T) {
	// Arrange: L2 already holds alice's effective permissions, so every
	// CheckPermission call takes the cache-hit path this fix targets.
	ctx := context.Background()
	cache := newFakeCache()
	cache.store[fakeCacheKey(projectA, alice)] = rbac.NewPermissionSet().WithBit(0)
	permissions := &countingPermissions{entries: []rbac.CatalogEntry{
		{PermissionKey: "application.view", BitIndex: 0},
	}}

	svc := authz.NewService(
		&fakeRoleBindings{err: errMustNotBeCalled},
		&fakeGroups{err: errMustNotBeCalled},
		&fakeRoles{err: errMustNotBeCalled},
		permissions,
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	for i := range 10 {
		if _, err := svc.CheckPermission(ctx, projectA, alice, "application.view"); err != nil {
			t.Fatalf("CheckPermission call %d: %v", i, err)
		}
	}

	// Assert
	if got := permissions.callCount(); got != 1 {
		t.Fatalf("permissions.List call count = %d, want 1", got)
	}
}

func TestService_loadCatalog_reloadsAfterTTLExpiry(t *testing.T) {
	// Arrange
	ctx := context.Background()
	cache := newFakeCache()
	cache.store[fakeCacheKey(projectA, alice)] = rbac.NewPermissionSet().WithBit(0)
	permissions := &countingPermissions{entries: []rbac.CatalogEntry{
		{PermissionKey: "application.view", BitIndex: 0},
	}}

	now := time.Now()
	svc := authz.NewService(
		&fakeRoleBindings{err: errMustNotBeCalled},
		&fakeGroups{err: errMustNotBeCalled},
		&fakeRoles{err: errMustNotBeCalled},
		permissions,
		authz.WithEffectivePermissionsCache(cache),
		authz.WithCatalogTTL(2*time.Second),
		authz.WithClock(func() time.Time { return now }),
	)

	// Act
	if _, err := svc.CheckPermission(ctx, projectA, alice, "application.view"); err != nil {
		t.Fatalf("first CheckPermission: %v", err)
	}
	now = now.Add(3 * time.Second)
	if _, err := svc.CheckPermission(ctx, projectA, alice, "application.view"); err != nil {
		t.Fatalf("second CheckPermission: %v", err)
	}

	// Assert
	if got := permissions.callCount(); got != 2 {
		t.Fatalf("permissions.List call count = %d, want 2 (one before and one after TTL expiry)", got)
	}
}

func TestService_loadCatalog_repositoryErrorIsNotCached(t *testing.T) {
	// Arrange: the first List call fails - that failure must not be treated
	// as "cached and valid", or every subsequent call would fail too even
	// after Postgres recovers.
	ctx := context.Background()
	cache := newFakeCache()
	cache.store[fakeCacheKey(projectA, alice)] = rbac.NewPermissionSet().WithBit(0)
	permissions := &countingPermissions{
		entries:  []rbac.CatalogEntry{{PermissionKey: "application.view", BitIndex: 0}},
		failNext: true,
		err:      errors.New("postgres: connection refused"),
	}

	svc := authz.NewService(
		&fakeRoleBindings{err: errMustNotBeCalled},
		&fakeGroups{err: errMustNotBeCalled},
		&fakeRoles{err: errMustNotBeCalled},
		permissions,
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	_, firstErr := svc.CheckPermission(ctx, projectA, alice, "application.view")
	_, secondErr := svc.CheckPermission(ctx, projectA, alice, "application.view")

	// Assert
	if firstErr == nil {
		t.Fatal("expected the first call to surface the repository error")
	}
	if secondErr != nil {
		t.Fatalf("expected the second call to retry and succeed, got: %v", secondErr)
	}
	if got := permissions.callCount(); got != 2 {
		t.Fatalf("permissions.List call count = %d, want 2 (retried after the failed load)", got)
	}
}

func TestService_loadCatalog_concurrentCallsAreRaceFreeAndCoalesced(t *testing.T) {
	// Arrange: Service is shared across concurrent gRPC calls in production,
	// so this proves both concurrency safety (run with -race) and that
	// concurrent cache refills coalesce into a single Postgres round trip.
	ctx := context.Background()
	cache := newFakeCache()
	cache.store[fakeCacheKey(projectA, alice)] = rbac.NewPermissionSet().WithBit(0)
	permissions := &countingPermissions{entries: []rbac.CatalogEntry{
		{PermissionKey: "application.view", BitIndex: 0},
	}}

	svc := authz.NewService(
		&fakeRoleBindings{err: errMustNotBeCalled},
		&fakeGroups{err: errMustNotBeCalled},
		&fakeRoles{err: errMustNotBeCalled},
		permissions,
		authz.WithEffectivePermissionsCache(cache),
	)

	// Act
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if _, err := svc.CheckPermission(ctx, projectA, alice, "application.view"); err != nil {
				t.Errorf("concurrent CheckPermission: %v", err)
			}
		})
	}
	wg.Wait()

	// Assert
	if got := permissions.callCount(); got != 1 {
		t.Fatalf("permissions.List call count = %d, want 1", got)
	}
}
