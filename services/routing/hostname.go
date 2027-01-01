// Package routing implements the Routing Service (routing-service-design.md):
// custom-domain claims, DNS verification and the gRPC surface of routing-admin.
package routing

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

const (
	maxHostnameLen = 253
	maxLabelLen    = 63
)

// ErrInvalidHostname wraps every reason a hostname is refused (ADR-0104 5.).
var ErrInvalidHostname = errors.New("routing: invalid hostname")

// HostnamePolicy decides which hostnames tenants may claim. The check also
// guards the value before it is embedded into a Traefik Host(`...`) rule.
type HostnamePolicy struct {
	// AppsBaseDomain is PLATFORM_APPS_BASE_DOMAIN; it and everything under it
	// (including per-cluster subdomains) belong to the platform.
	AppsBaseDomain string
	// ReservedDomains are platform hostnames (Console, API, registry, ...);
	// each one and everything under it is refused.
	ReservedDomains []string
}

// Normalize returns the canonical form of raw (lowercase, punycode, no
// trailing dot) or an error wrapping ErrInvalidHostname.
func (p HostnamePolicy) Normalize(raw string) (string, error) {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if h == "" {
		return "", invalid("hostname is empty")
	}
	ascii, err := idna.Lookup.ToASCII(h)
	if err != nil {
		return "", invalid("hostname is not a valid domain name")
	}
	h = ascii

	if err := validateSyntax(h); err != nil {
		return "", err
	}
	if _, err := publicsuffix.EffectiveTLDPlusOne(h); err != nil {
		return "", invalid("hostname must be below a public suffix")
	}
	if p.underPlatformDomain(h) {
		return "", invalid("hostname belongs to the platform")
	}
	return h, nil
}

func validateSyntax(h string) error {
	if len(h) > maxHostnameLen {
		return invalid("hostname is longer than 253 characters")
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return invalid("IP addresses are not allowed")
	}
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return invalid("hostname must have at least two labels")
	}
	for _, l := range labels {
		if err := validateLabel(l); err != nil {
			return err
		}
	}
	return nil
}

func validateLabel(l string) error {
	if l == "" {
		return invalid("hostname has an empty label")
	}
	if len(l) > maxLabelLen {
		return invalid("hostname has a label longer than 63 characters")
	}
	if l[0] == '-' || l[len(l)-1] == '-' {
		return invalid("hostname labels must not start or end with '-'")
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return invalid("hostname may contain only a-z, 0-9 and '-'")
		}
	}
	return nil
}

func (p HostnamePolicy) underPlatformDomain(h string) bool {
	if p.AppsBaseDomain != "" && isSameOrSubdomain(h, p.AppsBaseDomain) {
		return true
	}
	for _, r := range p.ReservedDomains {
		if isSameOrSubdomain(h, r) {
			return true
		}
	}
	return false
}

func isSameOrSubdomain(h, domain string) bool {
	d := strings.ToLower(strings.TrimSuffix(domain, "."))
	return h == d || strings.HasSuffix(h, "."+d)
}

func invalid(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidHostname, reason)
}
