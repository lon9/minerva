package clusterprobe

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubConn struct{ net.Conn }

func (stubConn) Close() error { return nil }

// network answers the dials and lookups of a run from fixed sets.
type network struct {
	// mu guards dials: the probes of a run are tried together.
	mu        sync.Mutex
	listening map[string]bool
	names     map[string]bool
	dials     map[string]int
	// opensAfter makes an address refuse its first dials, as while a policy or
	// a name is still being programmed.
	opensAfter map[string]int
}

func (n *network) runner() Runner {
	if n.dials == nil {
		n.dials = map[string]int{}
	}
	return Runner{
		Dial: func(_ context.Context, address string) (net.Conn, error) {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.dials[address]++
			if n.listening[address] && n.dials[address] > n.opensAfter[address] {
				return stubConn{}, nil
			}
			return nil, errors.New("i/o timeout")
		},
		Lookup: func(_ context.Context, name string) error {
			if n.names[name] {
				return nil
			}
			return errors.New("no such host")
		},
		Attempts: 3,
		Interval: time.Millisecond,
		Timeout:  time.Second,
	}
}

func TestRunJudgesEveryProbeAgainstItsExpectation(t *testing.T) {
	n := &network{listening: map[string]bool{"10.0.0.1:8080": true, "10.0.0.2:443": true},
		names: map[string]bool{"kubernetes.default.svc": true}}

	got := n.runner().Run(context.Background(), []Probe{
		{Name: "same", Type: TypeTCP, Address: "10.0.0.1:8080", Expect: ExpectOpen},
		{Name: "leak", Type: TypeTCP, Address: "10.0.0.2:443", Expect: ExpectClosed},
		{Name: "blocked", Type: TypeTCP, Address: "10.0.0.3:443", Expect: ExpectClosed},
		{Name: "cut", Type: TypeTCP, Address: "10.0.0.4:443", Expect: ExpectOpen},
		{Name: "dns", Type: TypeDNS, Address: "kubernetes.default.svc", Expect: ExpectOpen},
		{Name: "no-dns", Type: TypeDNS, Address: "missing.invalid", Expect: ExpectOpen},
	})

	passed := map[string]bool{}
	for _, r := range got {
		passed[r.Name] = r.Pass
	}
	assert.Equal(t, map[string]bool{"same": true, "leak": false, "blocked": true,
		"cut": false, "dns": true, "no-dns": false}, passed)
}

func TestRunRetriesWhatShouldBeOpen(t *testing.T) {
	n := &network{listening: map[string]bool{"10.0.0.1:80": true}, opensAfter: map[string]int{"10.0.0.1:80": 2}}

	got := n.runner().Run(context.Background(),
		[]Probe{{Name: "late", Type: TypeTCP, Address: "10.0.0.1:80", Expect: ExpectOpen}})

	require.Len(t, got, 1)
	assert.True(t, got[0].Pass, got[0].Got)
}

// One connection through is a leak, so nothing that should be closed is retried.
func TestRunDoesNotRetryWhatShouldBeClosed(t *testing.T) {
	n := &network{listening: map[string]bool{"10.0.0.1:80": true}}

	got := n.runner().Run(context.Background(),
		[]Probe{{Name: "leak", Type: TypeTCP, Address: "10.0.0.1:80", Expect: ExpectClosed}})

	assert.False(t, got[0].Pass)
	assert.Equal(t, 1, n.dials["10.0.0.1:80"])
}

// A name that does not resolve would look closed without anything being tested.
func TestRunRefusesAClosedProbeByName(t *testing.T) {
	n := &network{}

	got := n.runner().Run(context.Background(),
		[]Probe{{Name: "by-name", Type: TypeTCP, Address: "kubernetes.default.svc:443", Expect: ExpectClosed}})

	assert.False(t, got[0].Pass)
	assert.Contains(t, got[0].Got, "IP address")
	assert.Empty(t, n.dials)
}

func TestRunFailsAProbeItDoesNotUnderstand(t *testing.T) {
	got := (&network{}).runner().Run(context.Background(), []Probe{
		{Name: "type", Type: "udp", Address: "10.0.0.1:53", Expect: ExpectClosed},
		{Name: "expect", Type: TypeTCP, Address: "10.0.0.1:53", Expect: "maybe"},
		{Name: "dns-closed", Type: TypeDNS, Address: "example.com", Expect: ExpectClosed},
	})

	for _, r := range got {
		assert.False(t, r.Pass, r.Name)
	}
}

func TestResultsFitATerminationMessage(t *testing.T) {
	results := make([]Result, 16)
	for i := range results {
		results[i] = Result{Name: strings.Repeat("n", 40), Got: strings.Repeat("e", 2000)}
	}

	raw, err := EncodeResults(results)

	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), TerminationMessageLimit)
	decoded, err := DecodeResults(string(raw))
	require.NoError(t, err)
	assert.Len(t, decoded, len(results))
}

func TestResultsThatCannotFitAreAnError(t *testing.T) {
	_, err := EncodeResults(make([]Result, 500))

	assert.Error(t, err)
}

func TestProbesRoundTrip(t *testing.T) {
	probes := []Probe{{Name: "a", Type: TypeTCP, Address: "10.0.0.1:1", Expect: ExpectClosed}}

	raw, err := EncodeProbes(probes)
	require.NoError(t, err)
	got, err := DecodeProbes(raw)

	require.NoError(t, err)
	assert.Equal(t, probes, got)
}

func TestDecodeProbesRefusesAnEmptyList(t *testing.T) {
	for _, raw := range []string{"", "[]", "not json"} {
		_, err := DecodeProbes(raw)

		assert.Error(t, err, raw)
	}
}
