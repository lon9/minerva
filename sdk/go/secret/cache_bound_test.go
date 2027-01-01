package secret

import (
	"strconv"
	"testing"
	"time"

	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

func TestCache_dropsExpiredValuesAndHoldsAtMostItsLimit(t *testing.T) {
	// Arrange
	now := time.Unix(1_000, 0)
	c := &Client{ttl: time.Minute, now: func() time.Time { return now }, cache: map[cacheKey]cacheEntry{}}
	put := func(name string) {
		c.store(cacheKey{name: name}, &secretv1.AccessSecretVersionResponse{}, now.Add(c.ttl))
	}

	// Act: an expired value goes when another is stored.
	put("expired")
	now = now.Add(2 * time.Minute)
	put("live")

	// Assert
	if _, ok := c.cache[cacheKey{name: "expired"}]; ok || len(c.cache) != 1 {
		t.Fatalf("cache holds %d entries, want only the live one", len(c.cache))
	}

	// Act: past the limit, the value expiring first goes.
	for i := range maxCacheEntries {
		now = now.Add(time.Millisecond)
		put(strconv.Itoa(i))
	}

	// Assert
	if _, ok := c.cache[cacheKey{name: "live"}]; ok || len(c.cache) != maxCacheEntries {
		t.Fatalf("cache holds %d entries, want %d without the oldest", len(c.cache), maxCacheEntries)
	}
}

func TestCache_dropsAnExpiredValueWithoutAnotherStore(t *testing.T) {
	// Arrange
	c := &Client{ttl: 20 * time.Millisecond, now: time.Now, cache: map[cacheKey]cacheEntry{}}
	size := func() int {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.cache)
	}

	// Act
	c.store(cacheKey{name: "a"}, &secretv1.AccessSecretVersionResponse{}, c.now().Add(c.ttl))

	// Assert
	for deadline := time.Now().Add(2 * time.Second); size() != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("cache still holds %d entries after the TTL", size())
		}
	}
}
