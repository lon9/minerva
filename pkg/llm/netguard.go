package llm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/lon9/minerva/pkg/netguard"
)

// ErrBlockedAddress means a connection was refused because the host is, or
// resolves to, an address that is not publicly routable.
var ErrBlockedAddress = errors.New("llm: address is not publicly routable")

const (
	dialTimeout           = 10 * time.Second
	tlsHandshakeTimeout   = 10 * time.Second
	responseHeaderTimeout = 120 * time.Second
)

// HTTPOptions configures NewHTTPClient.
type HTTPOptions struct {
	// AllowInsecure is the development exception: it disables the address check
	// so a local server (for example Ollama) can be reached. Keep it off in
	// production.
	AllowInsecure bool
	// Resolver looks up a host name; nil uses the system resolver.
	Resolver func(ctx context.Context, host string) ([]net.IP, error)

	dial func(ctx context.Context, network, addr string) (net.Conn, error) // test seam
}

// NewHTTPClient returns a client for provider endpoints that cannot be steered
// at internal addresses: the host is resolved once, every resolved address must
// be public, and the connection goes to that validated IP (so a second DNS
// answer cannot redirect it). Redirects are not followed, and environment
// proxies are ignored because they would bypass the check.
func NewHTTPClient(opts HTTPOptions) *http.Client {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           guardedDialContext(opts),
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       90 * time.Second,
	}
	return &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func guardedDialContext(opts HTTPOptions) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dial := opts.dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: dialTimeout}).DialContext
	}
	if opts.AllowInsecure {
		return dial
	}
	resolve := opts.Resolver
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]net.IP, error) {
			return net.DefaultResolver.LookupIP(ctx, "ip", host)
		}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("llm: invalid address %q: %w", addr, err)
		}
		addrs, err := resolveHost(ctx, resolve, host)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			if !netguard.IsPublic(a) {
				return nil, fmt.Errorf("%w: %s", ErrBlockedAddress, host)
			}
		}
		var lastErr error
		for _, a := range addrs {
			conn, err := dial(ctx, network, net.JoinHostPort(a.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

func resolveHost(ctx context.Context, resolve func(context.Context, string) ([]net.IP, error), host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	ips, err := resolve(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("llm: resolve %q: %w", host, err)
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		a, ok := netip.AddrFromSlice(ip)
		if !ok {
			return nil, fmt.Errorf("llm: resolve %q: invalid address", host)
		}
		out = append(out, a.Unmap())
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("llm: resolve %q: no addresses", host)
	}
	return out, nil
}
