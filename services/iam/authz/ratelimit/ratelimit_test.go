package ratelimit_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/require"
	"github.com/valkey-io/valkey-go"

	"github.com/lon9/minerva/services/iam/authz/ratelimit"
)

func newLimiter(t *testing.T, limits ...ratelimit.Limit) (*ratelimit.Limiter, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	client, err := valkey.NewClient(valkey.ClientOption{InitAddress: []string{server.Addr()}, DisableCache: true, ForceSingleClient: true})
	require.NoError(t, err)
	t.Cleanup(client.Close)
	return ratelimit.New(client, limits...), server
}

// allow calls Allow once and returns the wait it asks for (0: admitted).
func allow(t *testing.T, l *ratelimit.Limiter, principal, client string) time.Duration {
	t.Helper()
	retryAfter, err := l.Allow(context.Background(), principal, client)
	require.NoError(t, err)
	return retryAfter
}

func TestLimiter_admitsUpToTheLimitThenAsksToWaitForTheWindow(t *testing.T) {
	l, server := newLimiter(t, ratelimit.Limit{Window: time.Minute, Max: 2})

	require.Zero(t, allow(t, l, "u", "c"))
	require.Zero(t, allow(t, l, "u", "c"))
	require.Equal(t, time.Minute, allow(t, l, "u", "c"))

	server.FastForward(time.Minute)
	require.Zero(t, allow(t, l, "u", "c"))
}

func TestLimiter_countsEachUserAndClientApart(t *testing.T) {
	l, _ := newLimiter(t, ratelimit.Limit{Window: time.Minute, Max: 1})

	require.Zero(t, allow(t, l, "u", "c"))

	require.Zero(t, allow(t, l, "u", "other"))
	require.Zero(t, allow(t, l, "other", "c"))
	require.NotZero(t, allow(t, l, "u", "c"))
}

func TestLimiter_doesNotChargeARefusedCallToTheLongerWindow(t *testing.T) {
	l, server := newLimiter(t,
		ratelimit.Limit{Window: time.Minute, Max: 1},
		ratelimit.Limit{Window: time.Hour, Max: 2})

	require.Zero(t, allow(t, l, "u", "c"))
	for range 5 {
		require.NotZero(t, allow(t, l, "u", "c"))
	}
	server.FastForward(time.Minute)

	require.Zero(t, allow(t, l, "u", "c"))
}

func TestLimiter_asksToWaitForTheLongestExhaustedWindow(t *testing.T) {
	l, _ := newLimiter(t,
		ratelimit.Limit{Window: time.Minute, Max: 1},
		ratelimit.Limit{Window: time.Hour, Max: 1})

	require.Zero(t, allow(t, l, "u", "c"))

	require.Equal(t, time.Hour, allow(t, l, "u", "c"))
}

func TestLimiter_keepsItsKeysInTheIAMNamespace(t *testing.T) {
	l, server := newLimiter(t, ratelimit.Limit{Window: time.Minute, Max: 1})

	allow(t, l, "u", "c")

	require.Equal(t, []string{"iam:mcp_rate:60:u:c"}, server.Keys())
}

func TestLimiter_withoutLimitsAdmitsEverything(t *testing.T) {
	l, server := newLimiter(t, ratelimit.Limit{Window: time.Minute, Max: 0})

	for range 3 {
		require.Zero(t, allow(t, l, "u", "c"))
	}
	require.Empty(t, server.Keys())
}

func TestLimiter_reportsAnUnreachableStore(t *testing.T) {
	l, server := newLimiter(t, ratelimit.Limit{Window: time.Minute, Max: 1})
	server.Close()

	_, err := l.Allow(context.Background(), "u", "c")

	require.Error(t, err)
}

func TestLimiter_capsAUserAcrossAllTheirClients(t *testing.T) {
	l, _ := newLimiter(t,
		ratelimit.Limit{Window: time.Minute, Max: 2},
		ratelimit.Limit{Window: time.Minute, Max: 3, PerUser: true})

	require.Zero(t, allow(t, l, "u", "a"))
	require.Zero(t, allow(t, l, "u", "a"))
	require.Zero(t, allow(t, l, "u", "b"))

	require.NotZero(t, allow(t, l, "u", "c"), "a new client must not get around the user's limit")
	require.Zero(t, allow(t, l, "other", "c"))
}

func TestLimiter_doesNotChargeTheUserForACallTheClientLimitRefuses(t *testing.T) {
	l, _ := newLimiter(t,
		ratelimit.Limit{Window: time.Minute, Max: 1},
		ratelimit.Limit{Window: time.Minute, Max: 2, PerUser: true})

	require.Zero(t, allow(t, l, "u", "a"))
	for range 5 {
		require.NotZero(t, allow(t, l, "u", "a"))
	}

	require.Zero(t, allow(t, l, "u", "b"))
}
