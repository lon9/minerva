package clusterprobe_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/clusterprobe"
)

func TestRunner_VerifiesTheCertificateOfATLSProbeWithItsRoots(t *testing.T) {
	var got []string
	runner := clusterprobe.Runner{
		Handshake: func(_ context.Context, address string, roots clusterprobe.Roots) error {
			got = append(got, address+" "+string(roots))
			return nil
		},
		Attempts: 1, Timeout: time.Second,
	}

	results := runner.Run(context.Background(), []clusterprobe.Probe{{Name: "rpc", Type: clusterprobe.TypeTLS,
		Address: "workload.platform.test:8002", Roots: clusterprobe.RootsPlatform, Expect: clusterprobe.ExpectOpen}})

	if len(results) != 1 || !results[0].Pass {
		t.Fatalf("results = %+v", results)
	}
	if strings.Join(got, ",") != "workload.platform.test:8002 platform" {
		t.Errorf("handshakes = %v", got)
	}
}

func TestRunner_ReportsWhyAHandshakeFailed(t *testing.T) {
	runner := clusterprobe.Runner{
		Handshake: func(context.Context, string, clusterprobe.Roots) error {
			return errors.New("x509: certificate signed by unknown authority")
		},
		Attempts: 2, Timeout: time.Second,
	}

	results := runner.Run(context.Background(), []clusterprobe.Probe{{Name: "api", Type: clusterprobe.TypeTLS,
		Address: "api.platform.test:443", Expect: clusterprobe.ExpectOpen}})

	if results[0].Pass || !strings.Contains(results[0].Got, "unknown authority") {
		t.Errorf("results = %+v", results)
	}
}

// A handshake that fails for a certificate is not a refused connection, so
// "closed" would pass for the wrong reason.
func TestRunner_RefusesATLSProbeItCannotJudge(t *testing.T) {
	handshake := func(context.Context, string, clusterprobe.Roots) error { return errors.New("not reached") }
	for name, probe := range map[string]clusterprobe.Probe{
		"expects closed": {Type: clusterprobe.TypeTLS, Address: "192.0.2.1:443", Expect: clusterprobe.ExpectClosed},
		"unknown roots": {Type: clusterprobe.TypeTLS, Address: "api.test:443", Roots: "other",
			Expect: clusterprobe.ExpectOpen},
		"roots without tls": {Type: clusterprobe.TypeTCP, Address: "api.test:443", Roots: clusterprobe.RootsPlatform,
			Expect: clusterprobe.ExpectOpen},
	} {
		t.Run(name, func(t *testing.T) {
			runner := clusterprobe.Runner{Handshake: handshake, Attempts: 1, Timeout: time.Second,
				Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("not reached") }}

			result := runner.Run(context.Background(), []clusterprobe.Probe{probe})[0]

			if result.Pass || strings.Contains(result.Got, "not reached") {
				t.Errorf("result = %+v", result)
			}
		})
	}
}

// Tried one after another, a handful of unreachable destinations would outlast
// the time verify waits for the Pod, which then says nothing about any of them.
func TestRunner_TriesTheProbesTogetherAndKeepsTheirOrder(t *testing.T) {
	const probes = 3
	var started sync.WaitGroup
	started.Add(probes)
	allStarted := make(chan struct{})
	go func() { started.Wait(); close(allStarted) }()
	runner := clusterprobe.Runner{
		Lookup: func(ctx context.Context, _ string) error {
			started.Done()
			select {
			case <-allStarted:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		Attempts: 1, Timeout: time.Second,
	}
	var asked []clusterprobe.Probe
	for _, name := range []string{"a", "b", "c"} {
		asked = append(asked, clusterprobe.Probe{Name: name, Type: clusterprobe.TypeDNS, Address: name,
			Expect: clusterprobe.ExpectOpen})
	}

	results := runner.Run(context.Background(), asked)

	for i, r := range results {
		if !r.Pass || r.Name != asked[i].Name {
			t.Errorf("results[%d] = %+v", i, r)
		}
	}
}

// Until what should be open is reached, a refused connection may only mean that
// the new Pod has no network yet, which would pass for an enforced policy.
func TestRunner_TriesWhatShouldBeClosedOnlyAfterWhatShouldBeOpen(t *testing.T) {
	var mu sync.Mutex
	var dialed []string
	runner := clusterprobe.Runner{
		Dial: func(_ context.Context, address string) (net.Conn, error) {
			mu.Lock()
			defer mu.Unlock()
			dialed = append(dialed, address)
			return nil, errors.New("the network is not up yet")
		},
		Attempts: 3, Interval: 5 * time.Millisecond, Timeout: time.Second,
	}

	runner.Run(context.Background(), []clusterprobe.Probe{
		{Name: "other", Type: clusterprobe.TypeTCP, Address: "192.0.2.2:8080", Expect: clusterprobe.ExpectClosed},
		{Name: "same", Type: clusterprobe.TypeTCP, Address: "192.0.2.1:8080", Expect: clusterprobe.ExpectOpen},
	})

	want := "192.0.2.1:8080,192.0.2.1:8080,192.0.2.1:8080,192.0.2.2:8080"
	if got := strings.Join(dialed, ","); got != want {
		t.Errorf("dialed %s, want %s", got, want)
	}
}
