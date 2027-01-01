// Package ratelimit counts how often a user's MCP client calls the control
// plane, across every IAM Authz replica (ADR-0162).
package ratelimit

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/lon9/minerva/pkg/valkeykey"
)

// storeTimeout bounds the check, which sits on every MCP call: a Valkey that
// does not answer must not hold the request.
const storeTimeout = 200 * time.Millisecond

const (
	keyKind     = "mcp_rate"
	userKeyKind = "mcp_rate_user"
)

// Limit admits at most Max calls in each Window. A Max of 0 is no limit.
type Limit struct {
	Window time.Duration
	Max    int
	// PerUser counts the calls of all of a user's clients together, so that
	// registering more clients (ADR-0165) does not raise what a user may do.
	// Otherwise each (user, client) pair is counted apart.
	PerUser bool
}

// admit counts one call against every window, unless one of them is full: then
// it counts nothing and returns how many milliseconds until the last full one
// ends. A refused call is not counted, so retrying a full minute does not use up
// the hour. ARGV holds each key's maximum and window in milliseconds.
var admit = valkey.NewLuaScript(`
local wait = 0
for i, key in ipairs(KEYS) do
  if tonumber(redis.call('GET', key) or '0') >= tonumber(ARGV[i * 2 - 1]) then
    wait = math.max(wait, redis.call('PTTL', key), 1)
  end
end
if wait > 0 then return wait end
for i, key in ipairs(KEYS) do
  if redis.call('INCR', key) == 1 then redis.call('PEXPIRE', key, ARGV[i * 2]) end
end
return 0
`)

// Limiter applies the same limits to every user and (user, client) pair,
// counted in fixed windows that start at the first call counted.
type Limiter struct {
	client valkey.Client
	limits []Limit
}

// New returns a Limiter over limits, ignoring those with no maximum.
func New(client valkey.Client, limits ...Limit) *Limiter {
	l := &Limiter{client: client}
	for _, limit := range limits {
		if limit.Max > 0 {
			l.limits = append(l.limits, limit)
		}
	}
	return l
}

// Allow counts one call by clientID on behalf of principalID. It returns 0 when
// the call is admitted, and otherwise how long until one would be.
func (l *Limiter) Allow(ctx context.Context, principalID, clientID string) (time.Duration, error) {
	if len(l.limits) == 0 {
		return 0, nil
	}
	keys := make([]string, 0, len(l.limits))
	args := make([]string, 0, 2*len(l.limits))
	for _, limit := range l.limits {
		window := strconv.FormatInt(int64(limit.Window/time.Second), 10)
		key := valkeykey.IAM.Key(keyKind, window, principalID, clientID)
		if limit.PerUser {
			key = valkeykey.IAM.Key(userKeyKind, window, principalID)
		}
		keys = append(keys, key)
		args = append(args, strconv.Itoa(limit.Max), strconv.FormatInt(limit.Window.Milliseconds(), 10))
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	wait, err := admit.Exec(ctx, l.client, keys, args).AsInt64()
	if err != nil {
		return 0, fmt.Errorf("ratelimit: count MCP call: %w", err)
	}
	return time.Duration(wait) * time.Millisecond, nil
}
