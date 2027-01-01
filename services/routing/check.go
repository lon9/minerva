package routing

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"
)

// DomainCheck is the outcome of one DNS check. It deliberately carries no raw
// DNS data, so the zone contents of other parties are never exposed.
type DomainCheck struct {
	TXTOK      bool      `json:"txt_ok"`
	TargetOK   bool      `json:"target_ok"`
	CAAWarning bool      `json:"caa_warning"`
	CheckedAt  time.Time `json:"checked_at"`
}

// Verified reports whether both ownership and routing target checks passed.
func (c DomainCheck) Verified() bool { return c.TXTOK && c.TargetOK }

// CAARecord is one CAA resource record.
type CAARecord struct {
	Tag   string
	Value string
}

// Resolver is the DNS surface the checker needs. Implementations resolve
// through the configured resolvers with a bounded timeout; "not found" must be
// reported as a *net.DNSError with IsNotFound so it can be told apart from an
// infrastructure failure.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	// LookupAddrs returns the A/AAAA addresses of host, following CNAMEs.
	LookupAddrs(ctx context.Context, host string) ([]netip.Addr, error)
	// LookupCAA returns the CAA records at exactly name (no tree climbing).
	LookupCAA(ctx context.Context, name string) ([]CAARecord, error)
}

// Checker verifies ownership (TXT) and routing target (addresses ⊆ probe) of a
// hostname (ADR-0104 1., 2.).
type Checker struct {
	Resolver Resolver
	// ProbeHost is routing-probe.<PLATFORM_APPS_BASE_DOMAIN>; its addresses are
	// the cluster's entry points.
	ProbeHost string
	// AllowedCAA is the issuer domain whose absence in CAA is only warned about.
	AllowedCAA string
	Now        func() time.Time
}

// Check runs the DNS checks for hostname. A resolver failure (timeout,
// SERVFAIL) is returned as an error and never as a negative verdict, so a DNS
// outage cannot flip a served domain to DNS_MISCONFIGURED.
func (c *Checker) Check(ctx context.Context, hostname, token string) (DomainCheck, error) {
	var out DomainCheck

	txtOK, err := c.TXTPresent(ctx, hostname, token)
	if err != nil {
		return out, err
	}
	out.TXTOK = txtOK

	targetOK, err := c.targetMatches(ctx, hostname)
	if err != nil {
		return out, err
	}
	out.TargetOK = targetOK

	out.CAAWarning = c.caaWarning(ctx, hostname)
	out.CheckedAt = c.Now()
	return out, nil
}

// TXTPresent reports whether hostname's challenge TXT record carries token.
// A missing record is false; a resolver failure is an error.
func (c *Checker) TXTPresent(ctx context.Context, hostname, token string) (bool, error) {
	name, _ := ChallengeRecord(hostname, token)
	txt, err := c.Resolver.LookupTXT(ctx, name)
	if err != nil && !isNotFound(err) {
		return false, fmt.Errorf("routing: lookup TXT %s: %w", name, err)
	}
	return TokenMatches(txt, token), nil
}

func (c *Checker) targetMatches(ctx context.Context, hostname string) (bool, error) {
	probe, err := c.Resolver.LookupAddrs(ctx, c.ProbeHost)
	if err != nil {
		return false, fmt.Errorf("routing: lookup probe host %s: %w", c.ProbeHost, err)
	}
	if len(probe) == 0 {
		return false, fmt.Errorf("routing: probe host %s has no addresses", c.ProbeHost)
	}
	got, err := c.Resolver.LookupAddrs(ctx, hostname)
	if err != nil {
		if isNotFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("routing: lookup addresses of %s: %w", hostname, err)
	}
	if len(got) == 0 {
		return false, nil
	}
	allowed := make(map[netip.Addr]struct{}, len(probe))
	for _, a := range probe {
		allowed[a.Unmap()] = struct{}{}
	}
	for _, a := range got {
		if _, ok := allowed[a.Unmap()]; !ok {
			return false, nil
		}
	}
	return true, nil
}

// caaWarning climbs from hostname to its parents (RFC 8659) and reports whether
// the nearest CAA record set restricts issuance to other CAs. Lookup failures
// never warn: the check is advisory.
func (c *Checker) caaWarning(ctx context.Context, hostname string) bool {
	for name := hostname; name != ""; name = parentDomain(name) {
		records, err := c.Resolver.LookupCAA(ctx, name)
		if err != nil {
			return false
		}
		if len(records) == 0 {
			continue
		}
		return !c.caaPermits(records)
	}
	return false
}

func (c *Checker) caaPermits(records []CAARecord) bool {
	restricted := false
	for _, r := range records {
		if !strings.EqualFold(r.Tag, "issue") {
			continue
		}
		restricted = true
		issuer, _, _ := strings.Cut(r.Value, ";")
		if strings.EqualFold(strings.TrimSpace(issuer), c.AllowedCAA) {
			return true
		}
	}
	return !restricted
}

func parentDomain(name string) string {
	_, rest, ok := strings.Cut(name, ".")
	if !ok {
		return ""
	}
	return rest
}

func isNotFound(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && dnsErr.IsNotFound
}
