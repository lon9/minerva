package routing

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeResolver struct {
	txt  map[string][]string
	ips  map[string][]netip.Addr
	caa  map[string][]CAARecord
	errs map[string]error
}

func (f *fakeResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if err := f.errs[name]; err != nil {
		return nil, err
	}
	v, ok := f.txt[name]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return v, nil
}

func (f *fakeResolver) LookupAddrs(_ context.Context, host string) ([]netip.Addr, error) {
	if err := f.errs[host]; err != nil {
		return nil, err
	}
	v, ok := f.ips[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return v, nil
}

func (f *fakeResolver) LookupCAA(_ context.Context, name string) ([]CAARecord, error) {
	return f.caa[name], f.errs["caa:"+name]
}

func addrs(s ...string) []netip.Addr {
	out := make([]netip.Addr, 0, len(s))
	for _, a := range s {
		out = append(out, netip.MustParseAddr(a))
	}
	return out
}

const probeHost = "routing-probe.apps.minerva.example"

func newChecker(r *fakeResolver) *Checker {
	return &Checker{
		Resolver:   r,
		ProbeHost:  probeHost,
		AllowedCAA: "letsencrypt.org",
		Now:        func() time.Time { return time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC) },
	}
}

func goodResolver() *fakeResolver {
	return &fakeResolver{
		txt: map[string][]string{"_minerva-challenge.www.example.com": {"minerva-verification=TOKEN"}},
		ips: map[string][]netip.Addr{
			"www.example.com": addrs("192.0.2.10"),
			probeHost:         addrs("192.0.2.10", "192.0.2.11"),
		},
	}
}

func TestChecker_Check_passesWhenTXTAndTargetMatch(t *testing.T) {
	c := newChecker(goodResolver())

	got, err := c.Check(context.Background(), "www.example.com", "TOKEN")

	require.NoError(t, err)
	require.True(t, got.TXTOK)
	require.True(t, got.TargetOK)
	require.False(t, got.CAAWarning)
	require.Equal(t, time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC), got.CheckedAt)
}

func TestChecker_Check_txtMismatchFailsOnlyTXT(t *testing.T) {
	r := goodResolver()
	r.txt["_minerva-challenge.www.example.com"] = []string{"minerva-verification=OTHER"}

	got, err := newChecker(r).Check(context.Background(), "www.example.com", "TOKEN")

	require.NoError(t, err)
	require.False(t, got.TXTOK)
	require.True(t, got.TargetOK)
}

func TestChecker_Check_missingTXTRecordIsNotAnError(t *testing.T) {
	r := goodResolver()
	delete(r.txt, "_minerva-challenge.www.example.com")

	got, err := newChecker(r).Check(context.Background(), "www.example.com", "TOKEN")

	require.NoError(t, err)
	require.False(t, got.TXTOK)
}

func TestChecker_Check_targetMustBeSubsetOfProbe(t *testing.T) {
	tests := []struct {
		name string
		got  []netip.Addr
		want bool
	}{
		{"single match", addrs("192.0.2.11"), true},
		{"all of probe", addrs("192.0.2.10", "192.0.2.11"), true},
		{"extra foreign address", addrs("192.0.2.10", "203.0.113.5"), false},
		{"only foreign address", addrs("203.0.113.5"), false},
		{"ipv4-mapped ipv6 compares equal", addrs("::ffff:192.0.2.10"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := goodResolver()
			r.ips["www.example.com"] = tt.got

			got, err := newChecker(r).Check(context.Background(), "www.example.com", "TOKEN")

			require.NoError(t, err)
			require.Equal(t, tt.want, got.TargetOK)
		})
	}
}

func TestChecker_Check_unresolvableHostIsTargetNotOK(t *testing.T) {
	r := goodResolver()
	delete(r.ips, "www.example.com")

	got, err := newChecker(r).Check(context.Background(), "www.example.com", "TOKEN")

	require.NoError(t, err)
	require.False(t, got.TargetOK)
}

func TestChecker_Check_resolverFailureIsAnErrorNotAVerdict(t *testing.T) {
	// A timeout must not flip an ACTIVE domain to DNS_MISCONFIGURED.
	boom := &net.DNSError{Err: "i/o timeout", IsTimeout: true}
	for _, key := range []string{"_minerva-challenge.www.example.com", "www.example.com", probeHost} {
		t.Run(key, func(t *testing.T) {
			r := goodResolver()
			r.errs = map[string]error{key: boom}

			_, err := newChecker(r).Check(context.Background(), "www.example.com", "TOKEN")

			require.Error(t, err)
			require.True(t, errors.Is(err, boom) || errors.As(err, new(*net.DNSError)))
		})
	}
}

func TestChecker_Check_emptyProbeIsAnError(t *testing.T) {
	r := goodResolver()
	r.ips[probeHost] = nil

	_, err := newChecker(r).Check(context.Background(), "www.example.com", "TOKEN")

	require.Error(t, err)
}

func TestChecker_Check_caaWarning(t *testing.T) {
	tests := []struct {
		name string
		caa  map[string][]CAARecord
		want bool
	}{
		{"no caa anywhere", nil, false},
		{"allows our issuer", map[string][]CAARecord{"www.example.com": {{Tag: "issue", Value: "letsencrypt.org"}}}, false},
		{"allows our issuer with parameters", map[string][]CAARecord{"www.example.com": {{Tag: "issue", Value: "letsencrypt.org; accounturi=x"}}}, false},
		{"only another issuer", map[string][]CAARecord{"www.example.com": {{Tag: "issue", Value: "digicert.com"}}}, true},
		{"forbids all issuance", map[string][]CAARecord{"www.example.com": {{Tag: "issue", Value: ";"}}}, true},
		{"parent zone decides when host has none", map[string][]CAARecord{"example.com": {{Tag: "issue", Value: "digicert.com"}}}, true},
		{"nearest record set wins", map[string][]CAARecord{
			"www.example.com": {{Tag: "issue", Value: "letsencrypt.org"}},
			"example.com":     {{Tag: "issue", Value: "digicert.com"}},
		}, false},
		{"iodef only does not restrict", map[string][]CAARecord{"www.example.com": {{Tag: "iodef", Value: "mailto:a@example.com"}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := goodResolver()
			r.caa = tt.caa

			got, err := newChecker(r).Check(context.Background(), "www.example.com", "TOKEN")

			require.NoError(t, err)
			require.Equal(t, tt.want, got.CAAWarning)
		})
	}
}

func TestChecker_Check_caaLookupFailureDoesNotWarnOrFail(t *testing.T) {
	r := goodResolver()
	r.errs = map[string]error{"caa:www.example.com": errors.New("servfail")}

	got, err := newChecker(r).Check(context.Background(), "www.example.com", "TOKEN")

	require.NoError(t, err)
	require.False(t, got.CAAWarning)
}
