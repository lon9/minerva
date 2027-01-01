// Package clusterprobe is what `minerva-operator clusters verify` asks its test
// Pods to try, and what they answer (design 6.4, cmd/cluster-verify-probe).
package clusterprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// EnvProbes holds the probes of a check Pod, as EncodeProbes writes them.
	EnvProbes = "VERIFY_PROBES"
	// EnvPlatformCA holds the PEM that RootsPlatform verifies against.
	EnvPlatformCA = "VERIFY_PLATFORM_CA"
	// TerminationMessageLimit is what the kubelet keeps of a termination message.
	TerminationMessageLimit = 4096
	// maxGotBytes bounds what one result says of what happened, and shrinks
	// when the results together do not fit.
	maxGotBytes = 160
)

// Type is how a probe is tried.
type Type string

const (
	// TypeTCP connects to host:port.
	TypeTCP Type = "tcp"
	// TypeDNS resolves a name.
	TypeDNS Type = "dns"
	// TypeTLS connects to host:port and verifies the server's certificate for
	// host. A server that then requires a client certificate still passes: under
	// TLS 1.3 it says so after the handshake, and the probe has none.
	TypeTLS Type = "tls"
	// TypeWrite writes a file in the directory and reads it back.
	TypeWrite Type = "write"
)

// Roots are what a TypeTLS probe verifies the certificate against.
type Roots string

const (
	// RootsSystem are the publicly trusted ones of the probe's image.
	RootsSystem Roots = ""
	// RootsPlatform is the CA in EnvPlatformCA.
	RootsPlatform Roots = "platform"
)

// Expectation is what has to happen for a probe to pass.
type Expectation string

const (
	ExpectOpen   Expectation = "open"
	ExpectClosed Expectation = "closed"
)

// Probe is one thing to try.
type Probe struct {
	Name    string      `json:"name"`
	Type    Type        `json:"type"`
	Address string      `json:"address"`
	Expect  Expectation `json:"expect"`
	// Roots is of a TypeTLS probe only.
	Roots Roots `json:"roots,omitempty"`
}

// Result is what one probe did. The names are short because the results have to
// fit a termination message.
type Result struct {
	Name string `json:"n"`
	Pass bool   `json:"ok"`
	Got  string `json:"got"`
}

// Runner tries probes. What should be open is tried again, because a policy or
// the cluster's DNS can lag behind a new Pod. What should be closed is tried
// once: one connection through is a leak.
type Runner struct {
	Dial   func(ctx context.Context, address string) (net.Conn, error)
	Lookup func(ctx context.Context, name string) error
	// Handshake connects to address and verifies its certificate with roots.
	Handshake func(ctx context.Context, address string, roots Roots) error
	// Write writes a file in directory and reads it back.
	Write    func(ctx context.Context, directory string) error
	Attempts int
	Interval time.Duration
	// Timeout bounds one attempt. A dropped packet shows only as a timeout.
	Timeout time.Duration
}

// Run tries what should be open, and then, once all of that has ended, what
// should be closed: before then a refused connection may only mean that the new
// Pod has no network yet. The probes of a phase run together, so that those that
// cannot be reached do not add up, and Dial, Lookup, Handshake and Write are
// called concurrently. The results are in the order of the probes.
func (r Runner) Run(ctx context.Context, probes []Probe) []Result {
	results := make([]Result, len(probes))
	for _, closed := range []bool{false, true} {
		var wg sync.WaitGroup
		for i, p := range probes {
			if (p.Expect == ExpectClosed) != closed {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = r.run(ctx, p)
			}()
		}
		wg.Wait()
	}
	return results
}

func (r Runner) run(ctx context.Context, p Probe) Result {
	if err := validate(p); err != nil {
		return Result{Name: p.Name, Got: err.Error()}
	}
	if p.Expect == ExpectClosed {
		if err := r.try(ctx, p); err != nil {
			return Result{Name: p.Name, Pass: true, Got: "closed: " + err.Error()}
		}
		return Result{Name: p.Name, Got: "open"}
	}
	got := "not tried: the runner allows no attempt"
	for attempt := 1; attempt <= r.Attempts; attempt++ {
		err := r.try(ctx, p)
		if err == nil {
			return Result{Name: p.Name, Pass: true, Got: "open"}
		}
		got = "closed: " + err.Error()
		if attempt == r.Attempts {
			break
		}
		select {
		case <-ctx.Done():
			return Result{Name: p.Name, Got: "closed: " + ctx.Err().Error()}
		case <-time.After(r.Interval):
		}
	}
	return Result{Name: p.Name, Got: got}
}

func (r Runner) try(ctx context.Context, p Probe) error {
	bounded, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	switch p.Type {
	case TypeDNS:
		return r.Lookup(bounded, p.Address)
	case TypeTLS:
		return r.Handshake(bounded, p.Address, p.Roots)
	case TypeWrite:
		return r.Write(bounded, p.Address)
	}
	conn, err := r.Dial(bounded, p.Address)
	if err != nil {
		return err
	}
	return conn.Close()
}

func validate(p Probe) error {
	if p.Expect != ExpectOpen && p.Expect != ExpectClosed {
		return fmt.Errorf("unknown expectation %q", p.Expect)
	}
	if p.Roots != RootsSystem && (p.Type != TypeTLS || p.Roots != RootsPlatform) {
		return fmt.Errorf("a %s probe cannot have the roots %q", p.Type, p.Roots)
	}
	switch p.Type {
	case TypeTLS:
		// A certificate that does not verify would pass for a refusal.
		if p.Expect != ExpectOpen {
			return errors.New("a tls probe can only expect open")
		}
		return nil
	case TypeDNS, TypeWrite:
		if p.Expect != ExpectOpen {
			return fmt.Errorf("a %s probe can only expect open", p.Type)
		}
		return nil
	case TypeTCP:
		if p.Expect == ExpectClosed {
			// With a name, a failure to resolve it would pass for a refusal.
			if _, err := netip.ParseAddrPort(p.Address); err != nil {
				return fmt.Errorf("a closed probe needs an IP address and port: %w", err)
			}
		}
		return nil
	}
	return fmt.Errorf("unknown probe type %q", p.Type)
}

// EncodeProbes writes probes for EnvProbes.
func EncodeProbes(probes []Probe) (string, error) {
	raw, err := json.Marshal(probes)
	if err != nil {
		return "", fmt.Errorf("encode the probes: %w", err)
	}
	return string(raw), nil
}

// DecodeProbes reads EnvProbes. No probe is an error: nothing would be checked.
func DecodeProbes(raw string) ([]Probe, error) {
	var probes []Probe
	if err := json.Unmarshal([]byte(raw), &probes); err != nil {
		return nil, fmt.Errorf("decode the probes: %w", err)
	}
	if len(probes) == 0 {
		return nil, errors.New("there is no probe")
	}
	return probes, nil
}

// EncodeResults writes results as a termination message, cutting what they say
// happened until they fit.
func EncodeResults(results []Result) ([]byte, error) {
	for limit := maxGotBytes; ; limit /= 2 {
		cut := make([]Result, len(results))
		for i, r := range results {
			cut[i] = Result{Name: r.Name, Pass: r.Pass, Got: truncate(r.Got, limit)}
		}
		raw, err := json.Marshal(cut)
		if err != nil {
			return nil, fmt.Errorf("encode the results: %w", err)
		}
		if len(raw) <= TerminationMessageLimit {
			return raw, nil
		}
		if limit == 0 {
			return nil, fmt.Errorf("%d results do not fit %d bytes", len(results), TerminationMessageLimit)
		}
	}
}

// DecodeResults reads a termination message.
func DecodeResults(message string) ([]Result, error) {
	var results []Result
	if err := json.Unmarshal([]byte(message), &results); err != nil {
		return nil, fmt.Errorf("decode the results: %w", err)
	}
	return results, nil
}

// truncate keeps at most limit bytes of s, without splitting a character.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}
