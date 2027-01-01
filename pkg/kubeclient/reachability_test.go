package kubeclient

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"k8s.io/client-go/rest"
)

const probeToken = "good-token"

// fakeAPIServer answers like an apiserver: discovery needs an authenticated
// caller, while /version is open to anyone.
func fakeAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/version":
			_, _ = io.WriteString(w, `{"major":"1","minor":"34"}`)
		case r.Header.Get("Authorization") == "":
			w.WriteHeader(http.StatusForbidden)
		case r.Header.Get("Authorization") != "Bearer "+probeToken:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/api":
			_, _ = io.WriteString(w, `{"kind":"APIVersions","versions":["v1"]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func hangingAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	return srv
}

// probeRegistry serves the clusters in configs; each cluster's kubeconfig
// "path" is its own ID.
func probeRegistry(configs map[string]*rest.Config) *Registry {
	paths := make(map[string]string, len(configs))
	for id := range configs {
		paths[id] = id
	}
	r := newRegistry(paths, nil)
	r.loadConfig = func(path string) (*rest.Config, error) {
		if configs[path] == nil {
			return nil, errors.New("no kubeconfig")
		}
		return rest.CopyConfig(configs[path]), nil
	}
	return r
}

func newTestReachability(t *testing.T, r *Registry, timeout time.Duration) (*reachability, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	m, err := newReachability(r, meter, timeout, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("newReachability: %v", err)
	}
	return m, reader
}

func collectReachable(t *testing.T, reader *sdkmetric.ManualReader) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect: %v", err)
	}
	out := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != ReachableMetricName {
				continue
			}
			gauge, ok := m.Data.(metricdata.Gauge[int64])
			if !ok {
				t.Fatalf("%s is a %T, want an int64 gauge", m.Name, m.Data)
			}
			for _, p := range gauge.DataPoints {
				id, _ := p.Attributes.Value("cluster")
				out[id.AsString()] = p.Value
			}
		}
	}
	return out
}

func TestReachability_NoSeriesBeforeTheFirstProbe(t *testing.T) {
	srv := fakeAPIServer(t)
	r := probeRegistry(map[string]*rest.Config{"wl1": {Host: srv.URL, BearerToken: probeToken}})
	_, reader := newTestReachability(t, r, time.Second)

	if got := collectReachable(t, reader); len(got) != 0 {
		t.Errorf("series before the first probe = %v, want none", got)
	}
}

func TestReachability_ReportsEveryConfiguredCluster(t *testing.T) {
	srv := fakeAPIServer(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	r := probeRegistry(map[string]*rest.Config{
		"ok":          {Host: srv.URL, BearerToken: probeToken},
		"wrong-token": {Host: srv.URL, BearerToken: "other-audience"},
		"no-token":    {Host: srv.URL},
		"down":        {Host: closed.URL, BearerToken: probeToken},
		"broken":      nil, // the kubeconfig cannot be loaded
	})
	m, reader := newTestReachability(t, r, 2*time.Second)

	m.probeAll(context.Background())

	want := map[string]int64{"ok": 1, "wrong-token": 0, "no-token": 0, "down": 0, "broken": 0}
	got := collectReachable(t, reader)
	if len(got) != len(want) {
		t.Fatalf("series = %v, want %v", got, want)
	}
	for id, v := range want {
		if got[id] != v {
			t.Errorf("cluster %q = %d, want %d", id, got[id], v)
		}
	}
}

func TestReachability_HangingClusterTimesOutWithoutDelayingTheOthers(t *testing.T) {
	ok, hang := fakeAPIServer(t), hangingAPIServer(t)
	r := probeRegistry(map[string]*rest.Config{
		"ok":   {Host: ok.URL, BearerToken: probeToken},
		"hang": {Host: hang.URL, BearerToken: probeToken},
	})
	m, reader := newTestReachability(t, r, 500*time.Millisecond)

	start := time.Now()
	m.probeAll(context.Background())

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("probeAll took %s, want about the probe timeout", elapsed)
	}
	if got := collectReachable(t, reader); got["ok"] != 1 || got["hang"] != 0 {
		t.Errorf("series = %v, want ok=1 hang=0", got)
	}
}

func TestReachability_FollowsAClusterThatRecovers(t *testing.T) {
	srv := fakeAPIServer(t)
	r := probeRegistry(map[string]*rest.Config{"wl1": {Host: srv.URL, BearerToken: "stale"}})
	m, reader := newTestReachability(t, r, time.Second)
	m.probeAll(context.Background())
	if got := collectReachable(t, reader); got["wl1"] != 0 {
		t.Fatalf("series = %v, want wl1=0", got)
	}

	// RESTConfig caches a successful load, so the credential is changed in the
	// cached copy, as a rotated tokenFile would.
	r.mu.Lock()
	r.configs["wl1"].BearerToken = probeToken
	r.mu.Unlock()
	m.probeAll(context.Background())

	if got := collectReachable(t, reader); got["wl1"] != 1 {
		t.Errorf("series = %v, want wl1=1", got)
	}
}

func TestReachability_ShutdownDoesNotReportClustersAsUnreachable(t *testing.T) {
	srv := fakeAPIServer(t)
	r := probeRegistry(map[string]*rest.Config{"wl1": {Host: srv.URL, BearerToken: probeToken}})
	m, reader := newTestReachability(t, r, time.Second)
	m.probeAll(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.probeAll(ctx)

	if got := collectReachable(t, reader); got["wl1"] != 1 {
		t.Errorf("series = %v, want the last real result wl1=1", got)
	}
}

func TestStartReachabilityProbe_ProbesAtOnce(t *testing.T) {
	srv := fakeAPIServer(t)
	r := probeRegistry(map[string]*rest.Config{"wl1": {Host: srv.URL, BearerToken: probeToken}})
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := r.StartReachabilityProbe(ctx, meter, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("StartReachabilityProbe: %v", err)
	}

	// Well inside reachabilityInterval, so only the immediate probe can answer.
	deadline := time.Now().Add(5 * time.Second)
	for collectReachable(t, reader)["wl1"] != 1 {
		if time.Now().After(deadline) {
			t.Fatal("no result without waiting for the first interval")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Every release that reaches the workload clusters must report them: `verify`
// (ADR-0147) fails a cluster that any replica of these releases does not report.
// StartRegistryFromEnv starts the probe, so a release added to the manifest
// without it is caught here.
func TestEveryKubeClustersReleaseStartsTheReachabilityProbe(t *testing.T) {
	manifest, err := os.ReadFile("../../deploy/dev/cluster/stack-values/kube-clusters.tsv")
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	// The function chart's service that holds the Registry is function-admin.
	binaries := map[string]string{"function": "function-admin"}
	releases := 0
	for line := range strings.Lines(string(manifest)) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		releases++
		binary := cmp.Or(binaries[fields[0]], fields[0])
		src, err := os.ReadFile("../../cmd/" + binary + "/main.go")
		if err != nil {
			t.Errorf("release %q: %v", fields[0], err)
			continue
		}
		if !strings.Contains(string(src), "kubeclient.StartRegistryFromEnv(ctx, os.Getenv, logger)") {
			t.Errorf("cmd/%s/main.go does not start the reachability probe", binary)
		}
	}
	if releases == 0 {
		t.Fatal("the manifest lists no release")
	}
}

func TestReachability_DropsTheSeriesOfARemovedCluster(t *testing.T) {
	// Arrange
	srv := fakeAPIServer(t)
	dir := t.TempDir()
	writeClusterFile(t, dir, "a", "A")
	writeClusterFile(t, dir, "b", "B")
	r, _ := newTestDirRegistry(t, dir)
	r.loadConfig = func(string) (*rest.Config, error) {
		return &rest.Config{Host: srv.URL, BearerToken: probeToken}, nil
	}
	m, reader := newTestReachability(t, r, 2*time.Second)
	m.probeAll(context.Background())
	if err := os.Remove(dir + "/b" + KubeconfigSuffix); err != nil {
		t.Fatal(err)
	}
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}

	// Act
	m.probeAll(context.Background())

	// Assert
	got := collectReachable(t, reader)
	if _, ok := got["b"]; ok || got["a"] != 1 {
		t.Fatalf("series = %v, want only a", got)
	}
}

// Every release that reaches the workload clusters must read its cluster list
// again while running, or a cluster added by `join` reaches it only at a
// restart. StartRegistryFromEnv starts the watch, so a release added to the manifest
// without it is caught here.
func TestEveryKubeClustersReleaseWatchesTheClusterDirectory(t *testing.T) {
	manifest, err := os.ReadFile("../../deploy/dev/cluster/stack-values/kube-clusters.tsv")
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	// The function chart's service that holds the Registry is function-admin.
	binaries := map[string]string{"function": "function-admin"}
	releases := 0
	for line := range strings.Lines(string(manifest)) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		releases++
		binary := cmp.Or(binaries[fields[0]], fields[0])
		src, err := os.ReadFile("../../cmd/" + binary + "/main.go")
		if err != nil {
			t.Errorf("release %q: %v", fields[0], err)
			continue
		}
		if !strings.Contains(string(src), "kubeclient.StartRegistryFromEnv(ctx, os.Getenv, logger)") {
			t.Errorf("cmd/%s/main.go does not watch the clusters directory", binary)
		}
	}
	if releases == 0 {
		t.Fatal("the manifest lists no release")
	}
}

func collectFingerprints(t *testing.T, reader *sdkmetric.ManualReader) map[string]string {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect: %v", err)
	}
	out := map[string]string{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			gauge, ok := m.Data.(metricdata.Gauge[int64])
			if !ok || m.Name != ReachableMetricName {
				continue
			}
			for _, p := range gauge.DataPoints {
				id, _ := p.Attributes.Value("cluster")
				fp, _ := p.Attributes.Value("fingerprint")
				out[id.AsString()] = fp.AsString()
			}
		}
	}
	return out
}

func TestReachability_ReportsTheFingerprintOfTheKubeconfigItProbedWith(t *testing.T) {
	srv := fakeAPIServer(t)
	dir := t.TempDir()
	writeClusterFile(t, dir, "wl1", "first")
	r, _ := newTestDirRegistry(t, dir)
	r.loadConfig = func(string) (*rest.Config, error) { return &rest.Config{Host: srv.URL, BearerToken: probeToken}, nil }
	m, reader := newTestReachability(t, r, 2*time.Second)

	m.probeAll(context.Background())
	before := collectFingerprints(t, reader)["wl1"]
	writeClusterFile(t, dir, "wl1", "second")
	if err := r.Refresh(); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	// The registry has moved on, but the gauge keeps what the last probe used.
	if got := collectFingerprints(t, reader)["wl1"]; got != before {
		t.Errorf("fingerprint changed before a new probe: %q -> %q", before, got)
	}
	m.probeAll(context.Background())

	after := collectFingerprints(t, reader)["wl1"]
	if before == "" || after == "" || before == after {
		t.Errorf("fingerprints = %q then %q, want two different non-empty values", before, after)
	}
	if after != r.Fingerprint("wl1") {
		t.Errorf("reported %q, registry has %q", after, r.Fingerprint("wl1"))
	}
}
