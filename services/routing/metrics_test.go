package routing

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/lon9/minerva/db/routingrepo"
)

type verificationRecord struct {
	result  string
	elapsed time.Duration
}

type fakeMetrics struct {
	mu            sync.Mutex
	verifications []verificationRecord
}

func (f *fakeMetrics) Verification(_ context.Context, result string, elapsed time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verifications = append(f.verifications, verificationRecord{result, elapsed})
}

func (f *fakeMetrics) results() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.verifications))
	for i, v := range f.verifications {
		out[i] = v.result
	}
	return out
}

func runWithMetrics(t *testing.T, d routingrepo.CustomDomain, store *fakeStore, r Resolver) []string {
	t.Helper()
	m := &fakeMetrics{}
	store.due = []routingrepo.CustomDomain{d}
	v := newVerifier(store, &fakeRealizer{}, r)
	v.Metrics = m
	_, err := v.RunOnce(context.Background())
	require.NoError(t, err)
	return m.results()
}

func TestVerifier_reportsOneResultPerCheckedDomain(t *testing.T) {
	pending := pendingDomain("d1", "www.example.com")
	active := pendingDomain("d2", "www.example.org")
	active.State = "ACTIVE"
	expired := pendingDomain("d3", "www.example.net")
	expired.CreatedAt = verifierNow.Add(-PendingExpiry)

	tests := []struct {
		name   string
		domain routingrepo.CustomDomain
		store  func() *fakeStore
		dns    func() Resolver
		want   string
	}{
		{"verified claim", pending, newFakeStore, func() Resolver { return resolverFor(pending) }, "verified"},
		{"still pending", pending, newFakeStore, func() Resolver { return resolverFor() }, "pending"},
		{"expired", expired, newFakeStore, func() Resolver { return resolverFor() }, "expired"},
		{"served and healthy", active, newFakeStore, func() Resolver { return resolverFor(active) }, "active"},
		{"served but DNS gone", active, newFakeStore, func() Resolver { return resolverFor() }, "dns_misconfigured"},
		{"hostname held by another domain", pending, func() *fakeStore {
			s := newFakeStore()
			s.provisionE = routingrepo.ErrHostnameHeld
			return s
		}, func() Resolver { return resolverFor(pending) }, "held"},
		{"DNS outage", active, newFakeStore, func() Resolver {
			r := resolverFor(active)
			r.errs = map[string]error{"www.example.org": &net.DNSError{Err: "i/o timeout", IsTimeout: true}}
			return r
		}, "dns_error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := runWithMetrics(t, tc.domain, tc.store(), tc.dns())

			require.Equal(t, []string{tc.want}, got)
		})
	}
}

func collectRouting(t *testing.T, setup func(meter *sdkmetric.MeterProvider)) map[string]metricdata.Metrics {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	setup(provider)

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func TestOTelMetrics_countsVerificationsByResultAndRecordsLatency(t *testing.T) {
	got := collectRouting(t, func(p *sdkmetric.MeterProvider) {
		m := NewOTelMetrics(p.Meter("test"))
		ctx := context.Background()
		m.Verification(ctx, "verified", 40*time.Millisecond)
		m.Verification(ctx, "verified", 60*time.Millisecond)
		m.Verification(ctx, "dns_error", time.Second)
	})

	sum, ok := got["minerva.routing.verifications"].Data.(metricdata.Sum[int64])
	require.True(t, ok, "verifications is %T", got["minerva.routing.verifications"].Data)
	counts := map[string]int64{}
	for _, dp := range sum.DataPoints {
		v, _ := dp.Attributes.Value("result")
		counts[v.AsString()] = dp.Value
	}
	require.Equal(t, map[string]int64{"verified": 2, "dns_error": 1}, counts)

	hist, ok := got["minerva.routing.verification.duration"].Data.(metricdata.Histogram[float64])
	require.True(t, ok, "duration is %T", got["minerva.routing.verification.duration"].Data)
	var n uint64
	for _, dp := range hist.DataPoints {
		n += dp.Count
	}
	require.EqualValues(t, 3, n)
}

type fakeStateCounter struct {
	counts map[string]int
	err    error
}

func (f fakeStateCounter) CountByState(context.Context) (map[string]int, error) {
	return f.counts, f.err
}

func TestRegisterDomainStateGauge_reportsEveryStateIncludingEmptyOnes(t *testing.T) {
	got := collectRouting(t, func(p *sdkmetric.MeterProvider) {
		err := RegisterDomainStateGauge(p.Meter("test"), fakeStateCounter{counts: map[string]int{"ACTIVE": 7, "PENDING_DNS": 2}})
		require.NoError(t, err)
	})

	gauge, ok := got["minerva.routing.domains"].Data.(metricdata.Gauge[int64])
	require.True(t, ok, "domains is %T", got["minerva.routing.domains"].Data)
	byState := map[string]int64{}
	for _, dp := range gauge.DataPoints {
		v, _ := dp.Attributes.Value(attribute.Key("state"))
		byState[v.AsString()] = dp.Value
	}
	// A state with no rows must read 0, not vanish, so alerts on "stuck in
	// PROVISIONING" and rate() over the series both keep working.
	require.Equal(t, int64(7), byState["ACTIVE"])
	require.Equal(t, int64(2), byState["PENDING_DNS"])
	require.Equal(t, int64(0), byState["PROVISIONING"])
	require.Equal(t, int64(0), byState["DNS_MISCONFIGURED"])
}

func TestRegisterDomainStateGauge_aFailingStoreReportsNothingInsteadOfZeros(t *testing.T) {
	got := collectRouting(t, func(p *sdkmetric.MeterProvider) {
		err := RegisterDomainStateGauge(p.Meter("test"), fakeStateCounter{err: errors.New("db down")})
		require.NoError(t, err)
	})

	if m, ok := got["minerva.routing.domains"]; ok {
		gauge, _ := m.Data.(metricdata.Gauge[int64])
		require.Empty(t, gauge.DataPoints, "a failed count must not look like zero domains")
	}
}
