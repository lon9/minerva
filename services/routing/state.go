package routing

import "time"

// State is the lifecycle state of a custom domain (ADR-0104 3.).
type State string

const (
	StatePendingDNS       State = "PENDING_DNS"
	StateProvisioning     State = "PROVISIONING"
	StateActive           State = "ACTIVE"
	StateDNSMisconfigured State = "DNS_MISCONFIGURED"
	StateFailed           State = "FAILED"
	StateExpired          State = "EXPIRED"
	StateReleased         State = "RELEASED"
	StateDeleting         State = "DELETING"
)

const (
	// PendingExpiry is how long an unverified claim is retried before EXPIRED.
	PendingExpiry = 7 * 24 * time.Hour

	fastCheckWindow = 30 * time.Minute
	fastCheckEvery  = time.Minute
	maxCheckBackoff = time.Hour
	recheckInterval = 24 * time.Hour
)

// HoldsHostname reports whether a domain in this state blocks other claims on
// the same hostname. It mirrors the partial unique index on custom_domains.
func (s State) HoldsHostname() bool {
	switch s {
	case StateProvisioning, StateActive, StateDNSMisconfigured, StateFailed, StateDeleting:
		return true
	}
	return false
}

// AfterCheck returns the state a domain moves to after a DNS check. age is the
// time since the claim was created. PROVISIONING→ACTIVE and failures are driven
// by the CustomDomain CRD status, not by DNS, so other states are unchanged.
func AfterCheck(s State, c DomainCheck, age time.Duration) State {
	switch s {
	case StatePendingDNS:
		if c.Verified() {
			return StateProvisioning
		}
		if age >= PendingExpiry {
			return StateExpired
		}
	case StateActive, StateDNSMisconfigured:
		if c.Verified() {
			return StateActive
		}
		return StateDNSMisconfigured
	}
	return s
}

// NextCheckDelay is the wait before the next DNS check. Unverified claims are
// polled every minute for the first 30 minutes, then back off exponentially
// with the claim's age up to one hour; served domains are rechecked daily.
func NextCheckDelay(s State, age time.Duration) time.Duration {
	if s != StatePendingDNS {
		return recheckInterval
	}
	if age < fastCheckWindow {
		return fastCheckEvery
	}
	delay := 2 * fastCheckEvery
	for window := 2 * fastCheckWindow; window <= age && delay < maxCheckBackoff; window *= 2 {
		delay *= 2
	}
	return min(delay, maxCheckBackoff)
}
