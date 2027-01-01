package trigger_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	fntrigger "github.com/lon9/minerva/services/function/trigger"
)

type fakeMetrics struct {
	mu      sync.Mutex
	results []string
}

func (f *fakeMetrics) Delivery(_ context.Context, result string, _ time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, result)
}

func (f *fakeMetrics) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.results...)
}

func TestRunner_reportsDeliveredAndNakResults(t *testing.T) {
	// Arrange
	js, cons := startJetStream(t)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	_, err := js.Publish(context.Background(), "t."+testStream, []byte("x"))
	require.NoError(t, err)
	m := &fakeMetrics{}
	r := newRunner(cons, srv.URL)
	r.Metrics = m

	// Act
	stop := runRunner(t, r)
	require.Eventually(t, func() bool { return len(m.snapshot()) == 2 }, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, stop())

	// Assert
	require.Equal(t, []string{fntrigger.ResultNak, fntrigger.ResultDelivered}, m.snapshot())
}

func TestOTelMetrics_countsDeliveriesByResultAndRecordsLatency(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	m := fntrigger.NewOTelMetrics(provider.Meter("test"))
	ctx := context.Background()

	// Act
	m.Delivery(ctx, fntrigger.ResultDelivered, 40*time.Millisecond)
	m.Delivery(ctx, fntrigger.ResultDelivered, 60*time.Millisecond)
	m.Delivery(ctx, fntrigger.ResultNak, time.Second)
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &rm))

	// Assert
	got := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			got[md.Name] = md
		}
	}
	sum, ok := got["minerva.function.trigger.deliveries"].Data.(metricdata.Sum[int64])
	require.True(t, ok, "deliveries is %T", got["minerva.function.trigger.deliveries"].Data)
	counts := map[string]int64{}
	for _, dp := range sum.DataPoints {
		v, _ := dp.Attributes.Value("result")
		counts[v.AsString()] = dp.Value
	}
	require.Equal(t, map[string]int64{fntrigger.ResultDelivered: 2, fntrigger.ResultNak: 1}, counts)
	hist, ok := got["minerva.function.trigger.delivery.duration"].Data.(metricdata.Histogram[float64])
	require.True(t, ok, "duration is %T", got["minerva.function.trigger.delivery.duration"].Data)
	var n uint64
	for _, dp := range hist.DataPoints {
		n += dp.Count
	}
	require.EqualValues(t, 3, n)
}
