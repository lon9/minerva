// Package tokenlifetime bounds a server stream by the access token that opened it.
package tokenlifetime

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

// Remaining is how long a stream opened with this Authorization header may
// stay open: until the bearer token expires, and never longer than limit. A
// stream is authenticated only when it opens, so ending it then keeps a
// deactivated user's access within ADR-0139's bound.
//
// The claim is read without verifying the signature: Traefik has already
// verified the token, and limit caps whatever it says.
func Remaining(authorization string, now time.Time, limit time.Duration) time.Duration {
	token, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok {
		return limit
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return limit
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return limit
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp == 0 {
		return limit
	}
	return min(max(time.Unix(claims.Exp, 0).Sub(now), 0), limit)
}
