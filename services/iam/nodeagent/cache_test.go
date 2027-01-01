package nodeagent_test

import (
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/iam/nodeagent"
)

func key(permissionKey string) nodeagent.CacheKey {
	return nodeagent.CacheKey{
		ProjectID:     "project-1",
		PrincipalType: rbac.PrincipalUser,
		PrincipalID:   "user-1",
		PermissionKey: permissionKey,
	}
}

func TestCache_Get_missesWhenKeyNeverSet(t *testing.T) {
	// Arrange
	c := nodeagent.NewCache(10, time.Second)

	// Act
	_, ok := c.Get(key("application.deploy"))

	// Assert
	if ok {
		t.Fatalf("expected miss for unset key, got hit")
	}
}

func TestCache_SetThenGet_returnsStoredValue(t *testing.T) {
	// Arrange
	tests := []struct {
		name    string
		allowed bool
	}{
		{"stores true", true},
		{"stores false", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := nodeagent.NewCache(10, time.Second)

			// Act
			c.Set(key("application.deploy"), tt.allowed)
			got, ok := c.Get(key("application.deploy"))

			// Assert
			if !ok {
				t.Fatalf("expected hit after Set, got miss")
			}
			if got != tt.allowed {
				t.Fatalf("expected %v, got %v", tt.allowed, got)
			}
		})
	}
}

func TestCache_Get_missesAfterTTLExpires(t *testing.T) {
	// Arrange: design doc 6.5 - L1 entries expire on a short TTL only (no push invalidation)
	now := time.Now()
	clock := func() time.Time { return now }
	c := nodeagent.NewCache(10, 5*time.Second, nodeagent.WithClock(clock))
	c.Set(key("application.deploy"), true)

	// Act: advance the fake clock past the TTL
	now = now.Add(5*time.Second + time.Millisecond)
	_, ok := c.Get(key("application.deploy"))

	// Assert
	if ok {
		t.Fatalf("expected miss after TTL expiry, got hit")
	}
}

func TestCache_Get_hitsJustBeforeTTLExpires(t *testing.T) {
	// Arrange
	now := time.Now()
	clock := func() time.Time { return now }
	c := nodeagent.NewCache(10, 5*time.Second, nodeagent.WithClock(clock))
	c.Set(key("application.deploy"), true)

	// Act
	now = now.Add(4 * time.Second)
	_, ok := c.Get(key("application.deploy"))

	// Assert
	if !ok {
		t.Fatalf("expected hit before TTL expiry, got miss")
	}
}

func TestCache_Set_evictsLeastRecentlyUsedWhenOverCapacity(t *testing.T) {
	// Arrange: capacity 2, so a 3rd distinct key must evict the least recently used one
	c := nodeagent.NewCache(2, time.Minute)
	c.Set(key("a"), true)
	c.Set(key("b"), true)

	// Act: touch "a" so "b" becomes least recently used, then insert a 3rd key
	c.Get(key("a"))
	c.Set(key("c"), true)

	// Assert
	if _, ok := c.Get(key("b")); ok {
		t.Fatalf("expected 'b' to be evicted as least recently used")
	}
	if _, ok := c.Get(key("a")); !ok {
		t.Fatalf("expected 'a' to survive eviction (recently touched)")
	}
	if _, ok := c.Get(key("c")); !ok {
		t.Fatalf("expected 'c' to survive as the just-inserted entry")
	}
}

func TestCache_Set_updatingExistingKeyDoesNotGrowSize(t *testing.T) {
	// Arrange
	c := nodeagent.NewCache(1, time.Minute)
	c.Set(key("a"), true)

	// Act: re-set the same key; capacity 1 must not evict it
	c.Set(key("a"), false)
	got, ok := c.Get(key("a"))

	// Assert
	if !ok {
		t.Fatalf("expected 'a' to still be present after re-Set")
	}
	if got != false {
		t.Fatalf("expected updated value false, got %v", got)
	}
}

func TestCache_ConcurrentGetSet_doesNotRace(t *testing.T) {
	// Arrange
	c := nodeagent.NewCache(100, time.Minute)
	var wg sync.WaitGroup

	// Act
	for i := range 50 {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			c.Set(key(string(rune('a'+i%26))), i%2 == 0)
		}(i)
		go func(i int) {
			defer wg.Done()
			c.Get(key(string(rune('a' + i%26))))
		}(i)
	}
	wg.Wait()

	// Assert: no assertion needed - the race detector (-race) is the check
}
