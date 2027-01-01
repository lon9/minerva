package auditlog

import "time"

// SetTokenRequestTimeout overrides the per-request timeout of the ingest
// token endpoint client for tests, and returns a function restoring it.
func SetTokenRequestTimeout(d time.Duration) (restore func()) {
	old := tokenRequestTimeout
	tokenRequestTimeout = d
	return func() { tokenRequestTimeout = old }
}
