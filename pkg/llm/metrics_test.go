package llm

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

type stubClient struct {
	resp *Response
	err  error
}

func (s stubClient) Complete(context.Context, Request) (*Response, error) { return s.resp, s.err }

func (s stubClient) Stream(_ context.Context, _ Request, onText func(string) error) (*Response, error) {
	if s.resp != nil {
		if err := onText(s.resp.Text); err != nil {
			return nil, err
		}
	}
	return s.resp, s.err
}

func newMetricsHarness(t *testing.T) (*sdkmetric.ManualReader, *sdkmetric.MeterProvider) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	return reader, provider
}

func collectMetrics(t *testing.T, reader *sdkmetric.ManualReader) map[string]metricdata.Metrics {
	t.Helper()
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

func durationPoints(t *testing.T, m metricdata.Metrics) []metricdata.HistogramDataPoint[float64] {
	t.Helper()
	h, ok := m.Data.(metricdata.Histogram[float64])
	require.True(t, ok, "%s is %T", m.Name, m.Data)
	return h.DataPoints
}

func pointAttr(dp metricdata.HistogramDataPoint[float64], key string) string {
	v, _ := dp.Attributes.Value(attribute.Key(key))
	return v.AsString()
}

func TestWithMetrics_recordsDurationAndTokensOnSuccess(t *testing.T) {
	// Arrange
	reader, provider := newMetricsHarness(t)
	inner := stubClient{resp: &Response{Text: "ok", Usage: Usage{InputTokens: 10, OutputTokens: 4}}}
	client := WithMetrics(inner, "openai_compatible", provider.Meter("test"))

	// Act
	_, err := client.Complete(context.Background(), Request{Model: "m"})

	// Assert
	require.NoError(t, err)
	got := collectMetrics(t, reader)
	points := durationPoints(t, got["minerva.ai.llm.request.duration"])
	require.Len(t, points, 1)
	require.Equal(t, uint64(1), points[0].Count)
	require.Equal(t, "openai_compatible", pointAttr(points[0], "provider"))
	require.Equal(t, "complete", pointAttr(points[0], "operation"))
	require.Equal(t, "ok", pointAttr(points[0], "outcome"))

	tokens, ok := got["minerva.ai.llm.tokens"].Data.(metricdata.Sum[int64])
	require.True(t, ok)
	byType := map[string]int64{}
	for _, dp := range tokens.DataPoints {
		v, _ := dp.Attributes.Value(attribute.Key("type"))
		byType[v.AsString()] = dp.Value
	}
	require.Equal(t, map[string]int64{"input": 10, "output": 4}, byType)
}

func TestWithMetrics_labelsFailuresByErrorKind(t *testing.T) {
	// Arrange
	reader, provider := newMetricsHarness(t)
	inner := stubClient{err: &Error{Kind: KindRateLimit, Status: 429}}
	client := WithMetrics(inner, "anthropic", provider.Meter("test"))

	// Act
	_, err := client.Complete(context.Background(), Request{})

	// Assert
	require.Error(t, err)
	got := collectMetrics(t, reader)
	points := durationPoints(t, got["minerva.ai.llm.request.duration"])
	require.Len(t, points, 1)
	require.Equal(t, "rate_limit", pointAttr(points[0], "outcome"))
	_, hasTokens := got["minerva.ai.llm.tokens"]
	require.False(t, hasTokens, "no tokens are counted for a failed call")
}

func TestWithMetrics_labelsStreamAndCanceledCalls(t *testing.T) {
	// Arrange
	reader, provider := newMetricsHarness(t)
	client := WithMetrics(stubClient{err: context.Canceled}, "anthropic", provider.Meter("test"))

	// Act
	_, err := client.Stream(context.Background(), Request{}, func(string) error { return nil })

	// Assert
	require.True(t, errors.Is(err, context.Canceled))
	points := durationPoints(t, collectMetrics(t, reader)["minerva.ai.llm.request.duration"])
	require.Len(t, points, 1)
	require.Equal(t, "stream", pointAttr(points[0], "operation"))
	require.Equal(t, "canceled", pointAttr(points[0], "outcome"))
}

func TestWithMetrics_passesResponseThroughUnchanged(t *testing.T) {
	// Arrange
	_, provider := newMetricsHarness(t)
	want := &Response{Text: "hello"}
	client := WithMetrics(stubClient{resp: want}, "p", provider.Meter("test"))

	// Act
	got, err := client.Complete(context.Background(), Request{})

	// Assert
	require.NoError(t, err)
	require.Same(t, want, got)
}
