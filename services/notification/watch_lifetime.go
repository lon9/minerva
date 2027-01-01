package notification

import "time"

// defaultMaxStreamLifetime bounds a WatchNotifications stream whose token
// expiry cannot be read: the access token's own lifetime (ADR-0139).
const defaultMaxStreamLifetime = 10 * time.Minute
