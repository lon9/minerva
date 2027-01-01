package routing

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/miekg/dns"
)

const (
	// DefaultDNSTimeout bounds one query to one server (design 4.).
	DefaultDNSTimeout = 5 * time.Second
	// maxCNAMEDepth bounds how many CNAME hops LookupAddrs follows itself when
	// the server did not return the final address (design 4.).
	maxCNAMEDepth = 8
)

// DNSResolver is the production Resolver. It asks the configured recursive
// servers in order (ROUTING_DNS_RESOLVERS), so results do not depend on the
// host's resolv.conf, and retries over TCP when an answer is truncated.
type DNSResolver struct {
	// Servers are "host" or "host:port" (port 53 by default).
	Servers []string
	// Timeout bounds each query to each server; DefaultDNSTimeout when zero.
	Timeout time.Duration
}

var _ Resolver = (*DNSResolver)(nil)

// LookupTXT returns the TXT records at name, the strings of each record joined.
func (r *DNSResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	msg, err := r.query(ctx, name, dns.TypeTXT)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rr := range msg.Answer {
		if t, ok := rr.(*dns.TXT); ok {
			out = append(out, strings.Join(t.Txt, ""))
		}
	}
	return out, nil
}

// LookupCAA returns the CAA records at exactly name. A name without any is not
// an error.
func (r *DNSResolver) LookupCAA(ctx context.Context, name string) ([]CAARecord, error) {
	msg, err := r.query(ctx, name, dns.TypeCAA)
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []CAARecord
	for _, rr := range msg.Answer {
		if c, ok := rr.(*dns.CAA); ok {
			out = append(out, CAARecord{Tag: c.Tag, Value: c.Value})
		}
	}
	return out, nil
}

// LookupAddrs returns the A and AAAA addresses of host, following CNAMEs. A
// recursive server normally resolves the chain itself; if it returns only the
// CNAME, up to maxCNAMEDepth hops are followed here.
func (r *DNSResolver) LookupAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	cur := dns.Fqdn(host)
	for range maxCNAMEDepth + 1 {
		answers, err := r.addrAnswers(ctx, cur)
		if err != nil {
			return nil, err
		}
		last, addrs := walkAnswers(cur, answers)
		if len(addrs) > 0 {
			return addrs, nil
		}
		if last == cur {
			return nil, nil
		}
		cur = last
	}
	return nil, fmt.Errorf("routing: CNAME chain of %s is longer than %d", host, maxCNAMEDepth)
}

// addrAnswers returns the answer sections of the A and AAAA queries for name.
// NXDOMAIN is reported as not found; NODATA for either is just empty.
func (r *DNSResolver) addrAnswers(ctx context.Context, name string) ([]dns.RR, error) {
	var answers []dns.RR
	for _, qtype := range []uint16{dns.TypeA, dns.TypeAAAA} {
		msg, err := r.query(ctx, name, qtype)
		if err != nil {
			return nil, err
		}
		answers = append(answers, msg.Answer...)
	}
	return answers, nil
}

// walkAnswers follows CNAMEs from start inside answers and returns the last
// name reached together with the addresses owned by names on that chain.
func walkAnswers(start string, answers []dns.RR) (last string, addrs []netip.Addr) {
	chain := map[string]bool{strings.ToLower(start): true}
	last = start
	for range maxCNAMEDepth {
		next := ""
		for _, rr := range answers {
			if c, ok := rr.(*dns.CNAME); ok && strings.EqualFold(c.Hdr.Name, last) {
				next = c.Target
				break
			}
		}
		if next == "" {
			break
		}
		last = next
		chain[strings.ToLower(next)] = true
	}
	for _, rr := range answers {
		if !chain[strings.ToLower(rr.Header().Name)] {
			continue
		}
		var ip net.IP
		switch v := rr.(type) {
		case *dns.A:
			ip = v.A
		case *dns.AAAA:
			ip = v.AAAA
		default:
			continue
		}
		if a, ok := netip.AddrFromSlice(ip); ok {
			addrs = append(addrs, a.Unmap())
		}
	}
	return last, addrs
}

// query asks the servers in order and returns the first NOERROR response.
// NXDOMAIN is authoritative and returned at once as a not-found *net.DNSError;
// anything else (timeout, SERVFAIL, REFUSED) moves on to the next server.
func (r *DNSResolver) query(ctx context.Context, name string, qtype uint16) (*dns.Msg, error) {
	if len(r.Servers) == 0 {
		return nil, errors.New("routing: no DNS resolvers configured")
	}
	req := new(dns.Msg)
	req.SetQuestion(dns.Fqdn(name), qtype)
	req.RecursionDesired = true

	var lastErr error
	for _, server := range r.Servers {
		network, addr := splitResolver(server)
		msg, err := r.exchange(ctx, req, network, addr)
		if err != nil {
			lastErr = &net.DNSError{Err: err.Error(), Name: name, Server: addr, IsTimeout: isTimeout(err), IsTemporary: true}
			continue
		}
		switch msg.Rcode {
		case dns.RcodeSuccess:
			return msg, nil
		case dns.RcodeNameError:
			return nil, &net.DNSError{Err: "no such host", Name: name, Server: addr, IsNotFound: true}
		default:
			lastErr = &net.DNSError{Err: dns.RcodeToString[msg.Rcode], Name: name, Server: addr, IsTemporary: true}
		}
	}
	return nil, lastErr
}

func (r *DNSResolver) exchange(ctx context.Context, req *dns.Msg, network, addr string) (*dns.Msg, error) {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = DefaultDNSTimeout
	}
	first := &dns.Client{Net: network, Timeout: timeout}
	msg, _, err := first.ExchangeContext(ctx, req, addr)
	if err == nil && msg.Truncated && network != "tcp" {
		tcp := &dns.Client{Net: "tcp", Timeout: timeout}
		msg, _, err = tcp.ExchangeContext(ctx, req, addr)
	}
	return msg, err
}

// tcpScheme marks a resolver that is only reachable over TCP (for example a
// `kubectl port-forward` to a cluster DNS in local dev).
const tcpScheme = "tcp://"

// splitResolver returns the network and host:port to query for one configured
// server: UDP with a TCP retry on truncation by default, TCP only for "tcp://".
func splitResolver(server string) (network, addr string) {
	if rest, ok := strings.CutPrefix(server, tcpScheme); ok {
		return "tcp", withDefaultPort(rest)
	}
	return "udp", withDefaultPort(server)
}

func withDefaultPort(server string) string {
	if _, _, err := net.SplitHostPort(server); err == nil {
		return server
	}
	return net.JoinHostPort(strings.Trim(server, "[]"), "53")
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
