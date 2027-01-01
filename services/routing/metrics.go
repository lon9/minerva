package routing

import (
	"context"
	"time"
)

// Results reported by Metrics.Verification. All but resultDNSError are the
// state the check moved the domain to (or kept it in), lower-cased; they are
// a closed set so they are safe metric attribute values.
const (
	resultVerified         = "verified"
	resultPending          = "pending"
	resultHeld             = "held"
	resultExpired          = "expired"
	resultActive           = "active"
	resultDNSMisconfigured = "dns_misconfigured"
	resultDNSError         = "dns_error"
)

// Metrics is what the verification worker reports (routing-service-design.md
// 運用). The production implementation is OTel-backed (NewOTelMetrics); tests
// use a fake.
type Metrics interface {
	// Verification records one DNS verification of a domain: the result and
	// how long the DNS lookups took. A resolver failure is "dns_error" and is
	// not a verdict on the domain.
	Verification(ctx context.Context, result string, elapsed time.Duration)
}

// nopMetrics discards everything. It is the default when no Metrics is given.
type nopMetrics struct{}

func (nopMetrics) Verification(context.Context, string, time.Duration) {}

// resultFor names the outcome of a check that moved a domain from prev to next.
func resultFor(prev, next State) string {
	switch {
	case prev == StatePendingDNS && next == StateProvisioning:
		return resultVerified
	case next == StateExpired:
		return resultExpired
	case next == StateActive:
		return resultActive
	case next == StateDNSMisconfigured:
		return resultDNSMisconfigured
	}
	return resultPending
}
