package ai

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"

	"github.com/lon9/minerva/pkg/netguard"
)

// maxAPIKeyBytes bounds a stored API key; real provider keys are far smaller.
const maxAPIKeyBytes = 4096

// EndpointPolicy decides whether a credential's base_url may be stored. The
// zero value is strict: https only, and every address the host resolves to must
// be publicly routable (no loopback, link-local such as the cloud metadata
// address, private, CGNAT, multicast or unspecified ranges).
//
// This is a creation-time check. The connection-time guard that defeats DNS
// rebinding and redirects is llm.NewHTTPClient.
type EndpointPolicy struct {
	// AllowInsecure is the development exception: it permits http and internal
	// addresses (for example a local Ollama). It must stay off in production.
	AllowInsecure bool
	// Resolver looks up a host name; nil uses the system resolver.
	Resolver func(ctx context.Context, host string) ([]net.IP, error)
}

// Check returns an error describing why rawURL is not an acceptable endpoint.
func (p EndpointPolicy) Check(ctx context.Context, rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.New("base_url is not a valid URL")
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && p.AllowInsecure:
	default:
		return errors.New("base_url must use https")
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("base_url must include a host")
	}
	if u.User != nil {
		return errors.New("base_url must not contain credentials")
	}
	if p.AllowInsecure {
		return nil
	}
	addrs, err := p.lookup(ctx, host)
	if err != nil {
		return errors.New("base_url host could not be resolved")
	}
	if len(addrs) == 0 {
		return errors.New("base_url host did not resolve to any address")
	}
	for _, a := range addrs {
		if !netguard.IsPublic(a) {
			return errors.New("base_url must point to a public address")
		}
	}
	return nil
}

func (p EndpointPolicy) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	resolve := p.Resolver
	if resolve == nil {
		resolve = func(ctx context.Context, h string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", h)
		}
	}
	ips, err := resolve(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve %q: %w", host, err)
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		a, ok := netip.AddrFromSlice(ip)
		if !ok {
			return nil, fmt.Errorf("resolve %q: invalid address", host)
		}
		out = append(out, a)
	}
	return out, nil
}

// normalizeAPIKey trims surrounding whitespace and enforces the size limit. An
// empty input stays empty (the caller decides whether that is allowed).
func normalizeAPIKey(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", invalid("api_key must not be blank")
	}
	if len(key) > maxAPIKeyBytes {
		return "", invalid("api_key must be at most %d bytes", maxAPIKeyBytes)
	}
	return key, nil
}
