// Package safehttp builds HTTP clients for calling URLs that tenants or
// operators supply (IdP issuers, notification webhooks). Unless AllowInsecure
// is set the client only follows https URLs and refuses to connect to
// loopback, private, link-local or unspecified addresses, checked on the
// resolved address at dial time so DNS rebinding cannot bypass it.
package safehttp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"

	"github.com/lon9/minerva/pkg/netguard"
)

const (
	// DefaultTimeout bounds a whole request when Options.Timeout is zero.
	DefaultTimeout = 10 * time.Second
	// MaxResponseBytes is the response size callers should bound reads to.
	MaxResponseBytes = 1 << 20
	maxRedirects     = 5
)

// Options configures New.
type Options struct {
	// AllowInsecure permits http and non-public addresses. Local development
	// and tests only.
	AllowInsecure bool
	// SameHostRedirectsOnly refuses redirects that leave the original host.
	SameHostRedirectsOnly bool
	// Timeout overrides DefaultTimeout.
	Timeout time.Duration
}

// New returns a client that enforces the SSRF rules in the package comment.
func New(opts Options) *http.Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	dialer := &net.Dialer{Timeout: timeout}
	if !opts.AllowInsecure {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || !netguard.IsPublic(ip) {
				return fmt.Errorf("safehttp: connection to non-public address %q refused", host)
			}
			return nil
		}
	}
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: timeout,
		Proxy:               nil, // a proxy would hide the destination from the dial check
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("safehttp: too many redirects")
			}
			if !opts.AllowInsecure && req.URL.Scheme != "https" {
				return errors.New("safehttp: redirect to non-https URL refused")
			}
			if opts.SameHostRedirectsOnly && req.URL.Host != via[0].URL.Host {
				return errors.New("safehttp: redirect to a different host refused")
			}
			return nil
		},
	}
}

// CheckURL validates a URL taken from configuration or a discovery document:
// it must be absolute, https (unless allowInsecure), carry a host and embed no
// credentials.
func CheckURL(raw string, allowInsecure bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("safehttp: %q is not an absolute URL", raw)
	}
	if u.Scheme != "https" && (!allowInsecure || u.Scheme != "http") {
		return nil, fmt.Errorf("safehttp: %q must use https", raw)
	}
	if u.User != nil {
		return nil, fmt.Errorf("safehttp: %q must not embed credentials", raw)
	}
	return u, nil
}
