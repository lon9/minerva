package crdmetrics_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	"github.com/lon9/minerva/pkg/crdmetrics"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func TestMetricsServer_ServesDefaultAndControllerRuntimeRegistries(t *testing.T) {
	// Arrange
	defaultGauge := prometheus.NewGauge(prometheus.GaugeOpts{Name: "crdmetrics_test_default_registry"})
	ctrlGauge := prometheus.NewGauge(prometheus.GaugeOpts{Name: "crdmetrics_test_ctrl_registry"})
	prometheus.MustRegister(defaultGauge)
	t.Cleanup(func() { prometheus.Unregister(defaultGauge) })
	ctrlmetrics.Registry.MustRegister(ctrlGauge)
	t.Cleanup(func() { ctrlmetrics.Registry.Unregister(ctrlGauge) })

	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- crdmetrics.NewMetricsServer(addr).Start(ctx) }()

	// Act
	var body string
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/metrics")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			body = string(b)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("metrics server never came up: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()

	// Assert
	if !strings.Contains(body, "crdmetrics_test_default_registry") || !strings.Contains(body, "crdmetrics_test_ctrl_registry") {
		t.Errorf("body is missing a registry:\n%s", body)
	}
	if err := <-done; err != nil {
		t.Errorf("Start returned %v on graceful shutdown", err)
	}
}

func TestMetricsServer_FailsWhenTheAddressIsTaken(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	if err := crdmetrics.NewMetricsServer(l.Addr().String()).Start(context.Background()); err == nil {
		t.Fatal("Start succeeded on an address already in use")
	}
}

func TestMetricsServer_ToleratesAFamilyRegisteredInBothRegistries(t *testing.T) {
	// Arrange: the Go runtime collectors live in both registries in a real process.
	newDup := func() prometheus.Gauge {
		return prometheus.NewGauge(prometheus.GaugeOpts{Name: "crdmetrics_test_duplicate"})
	}
	a, b := newDup(), newDup()
	prometheus.MustRegister(a)
	t.Cleanup(func() { prometheus.Unregister(a) })
	ctrlmetrics.Registry.MustRegister(b)
	t.Cleanup(func() { ctrlmetrics.Registry.Unregister(b) })

	addr := freeAddr(t)
	ctx := t.Context()
	go func() { _ = crdmetrics.NewMetricsServer(addr).Start(ctx) }()

	// Act
	var resp *http.Response
	var err error
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if resp, err = http.Get("http://" + addr + "/metrics"); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	// Assert
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d\n%s", resp.StatusCode, body)
	}
	if n := strings.Count(string(body), "# TYPE crdmetrics_test_duplicate"); n != 1 {
		t.Errorf("family exposed %d times, want once", n)
	}
}

// A standby replica waiting on the leader Lease must still serve /metrics (and the
// chart's TCP probes on that port), so the runnable must not wait for the election.
func TestMetricsServer_RunsWithoutLeaderElection(t *testing.T) {
	// Arrange
	var runnable manager.LeaderElectionRunnable = crdmetrics.NewMetricsServer(freeAddr(t))

	// Act
	needs := runnable.NeedLeaderElection()

	// Assert
	if needs {
		t.Fatal("metrics server must start on standby replicas too")
	}
}
