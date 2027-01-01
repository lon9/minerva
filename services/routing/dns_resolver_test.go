package routing

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"
)

// startDNSServer serves records from handler on a loopback UDP port.
func startDNSServer(t *testing.T, handler dns.HandlerFunc) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := &dns.Server{PacketConn: pc, Handler: handler}
	started := make(chan struct{})
	srv.NotifyStartedFunc = func() { close(started) }
	go func() { _ = srv.ActivateAndServe() }()
	<-started
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String()
}

func rr(t *testing.T, s string) dns.RR {
	t.Helper()
	r, err := dns.NewRR(s)
	require.NoError(t, err)
	return r
}

func newTestDNSResolver(server string) *DNSResolver {
	return &DNSResolver{Servers: []string{server}, Timeout: time.Second}
}

func TestDNSResolver_LookupTXT(t *testing.T) {
	server := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		if req.Question[0].Name == "_minerva-challenge.ok.example.com." {
			m.Answer = append(m.Answer, rr(t, `_minerva-challenge.ok.example.com. 60 IN TXT "minerva-verification=" "ABC"`))
		} else {
			m.Rcode = dns.RcodeNameError
		}
		_ = w.WriteMsg(m)
	})
	r := newTestDNSResolver(server)

	got, err := r.LookupTXT(context.Background(), "_minerva-challenge.ok.example.com")
	require.NoError(t, err)
	require.Equal(t, []string{"minerva-verification=ABC"}, got, "chunks of one record are joined")

	_, err = r.LookupTXT(context.Background(), "_minerva-challenge.missing.example.com")
	require.True(t, isNotFound(err), "NXDOMAIN must be reported as not found, got %v", err)
}

func TestDNSResolver_LookupAddrsFollowsCNAMEWithinTheAnswer(t *testing.T) {
	server := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		q := req.Question[0]
		if q.Name == "www.example.com." && q.Qtype == dns.TypeA {
			m.Answer = append(m.Answer,
				rr(t, "www.example.com. 60 IN CNAME app.apps.minerva.example."),
				rr(t, "app.apps.minerva.example. 60 IN A 192.0.2.10"))
		}
		_ = w.WriteMsg(m)
	})

	got, err := newTestDNSResolver(server).LookupAddrs(context.Background(), "www.example.com")

	require.NoError(t, err)
	require.Equal(t, []netip.Addr{netip.MustParseAddr("192.0.2.10")}, got)
}

func TestDNSResolver_LookupAddrsFollowsADanglingCNAMEChainItself(t *testing.T) {
	server := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		q := req.Question[0]
		switch {
		case q.Name == "www.example.com." && q.Qtype == dns.TypeA:
			m.Answer = append(m.Answer, rr(t, "www.example.com. 60 IN CNAME hop.example.net."))
		case q.Name == "hop.example.net." && q.Qtype == dns.TypeA:
			m.Answer = append(m.Answer, rr(t, "hop.example.net. 60 IN A 192.0.2.20"))
		}
		_ = w.WriteMsg(m)
	})

	got, err := newTestDNSResolver(server).LookupAddrs(context.Background(), "www.example.com")

	require.NoError(t, err)
	require.Equal(t, []netip.Addr{netip.MustParseAddr("192.0.2.20")}, got)
}

func TestDNSResolver_LookupAddrsStopsAtCNAMEDepthLimit(t *testing.T) {
	server := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		// Every name is a CNAME to a longer name: an endless chain.
		q := req.Question[0]
		if q.Qtype == dns.TypeA {
			m.Answer = append(m.Answer, rr(t, q.Name+" 60 IN CNAME x."+q.Name))
		}
		_ = w.WriteMsg(m)
	})

	_, err := newTestDNSResolver(server).LookupAddrs(context.Background(), "loop.example.com")

	require.Error(t, err)
	require.False(t, isNotFound(err))
}

func TestDNSResolver_LookupAddrsCollectsAAndAAAA(t *testing.T) {
	server := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		switch req.Question[0].Qtype {
		case dns.TypeA:
			m.Answer = append(m.Answer, rr(t, "h.example.com. 60 IN A 192.0.2.1"))
		case dns.TypeAAAA:
			m.Answer = append(m.Answer, rr(t, "h.example.com. 60 IN AAAA 2001:db8::1"))
		}
		_ = w.WriteMsg(m)
	})

	got, err := newTestDNSResolver(server).LookupAddrs(context.Background(), "h.example.com")

	require.NoError(t, err)
	require.ElementsMatch(t, []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")}, got)
}

func TestDNSResolver_LookupAddrsNXDOMAINIsNotFound(t *testing.T) {
	server := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		m.Rcode = dns.RcodeNameError
		_ = w.WriteMsg(m)
	})

	_, err := newTestDNSResolver(server).LookupAddrs(context.Background(), "nope.example.com")

	require.True(t, isNotFound(err), "got %v", err)
}

func TestDNSResolver_ServerFailureIsAnErrorNotNotFound(t *testing.T) {
	server := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		m.Rcode = dns.RcodeServerFailure
		_ = w.WriteMsg(m)
	})

	_, err := newTestDNSResolver(server).LookupTXT(context.Background(), "x.example.com")

	require.Error(t, err)
	require.False(t, isNotFound(err))
}

func TestDNSResolver_FallsBackToTheNextServer(t *testing.T) {
	bad := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		m.Rcode = dns.RcodeServerFailure
		_ = w.WriteMsg(m)
	})
	good := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		m.Answer = append(m.Answer, rr(t, `t.example.com. 60 IN TXT "v"`))
		_ = w.WriteMsg(m)
	})
	r := &DNSResolver{Servers: []string{bad, good}, Timeout: time.Second}

	got, err := r.LookupTXT(context.Background(), "t.example.com")

	require.NoError(t, err)
	require.Equal(t, []string{"v"}, got)
}

func TestDNSResolver_TimeoutIsAnError(t *testing.T) {
	// A UDP socket nobody answers on.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = pc.Close() })
	r := &DNSResolver{Servers: []string{pc.LocalAddr().String()}, Timeout: 100 * time.Millisecond}

	_, err = r.LookupTXT(context.Background(), "slow.example.com")

	require.Error(t, err)
	require.False(t, isNotFound(err))
}

func TestDNSResolver_LookupCAA(t *testing.T) {
	server := startDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		if req.Question[0].Name == "example.com." {
			m.Answer = append(m.Answer,
				rr(t, `example.com. 60 IN CAA 0 issue "letsencrypt.org"`),
				rr(t, `example.com. 60 IN CAA 0 iodef "mailto:sec@example.com"`))
		}
		_ = w.WriteMsg(m)
	})
	r := newTestDNSResolver(server)

	got, err := r.LookupCAA(context.Background(), "example.com")
	require.NoError(t, err)
	require.ElementsMatch(t, []CAARecord{
		{Tag: "issue", Value: "letsencrypt.org"},
		{Tag: "iodef", Value: "mailto:sec@example.com"},
	}, got)

	none, err := r.LookupCAA(context.Background(), "www.example.com")
	require.NoError(t, err)
	require.Empty(t, none)
}

// startTCPDNSServer serves records from handler on a loopback TCP port only, the
// way `kubectl port-forward` exposes a cluster DNS (it cannot carry UDP).
func startTCPDNSServer(t *testing.T, handler dns.HandlerFunc) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := &dns.Server{Listener: ln, Handler: handler}
	started := make(chan struct{})
	srv.NotifyStartedFunc = func() { close(started) }
	go func() { _ = srv.ActivateAndServe() }()
	<-started
	t.Cleanup(func() { _ = srv.Shutdown() })
	return ln.Addr().String()
}

func TestDNSResolver_TCPSchemeQueriesOverTCPOnly(t *testing.T) {
	// Arrange
	server := startTCPDNSServer(t, func(w dns.ResponseWriter, req *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(req)
		m.Answer = append(m.Answer, rr(t, `_minerva-challenge.ok.example.com. 60 IN TXT "minerva-verification=ABC"`))
		_ = w.WriteMsg(m)
	})
	r := newTestDNSResolver("tcp://" + server)

	// Act
	got, err := r.LookupTXT(context.Background(), "_minerva-challenge.ok.example.com")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"minerva-verification=ABC"}, got)
}

func TestDNSResolver_TCPSchemeDefaultsToPort53(t *testing.T) {
	// Arrange / Act
	network, addr := splitResolver("tcp://127.0.0.1")

	// Assert
	require.Equal(t, "tcp", network)
	require.Equal(t, "127.0.0.1:53", addr)
}

func TestDNSResolver_PlainAddressKeepsUDPWithTCPFallback(t *testing.T) {
	// Arrange / Act
	network, addr := splitResolver("1.1.1.1")

	// Assert
	require.Equal(t, "udp", network)
	require.Equal(t, "1.1.1.1:53", addr)
}
