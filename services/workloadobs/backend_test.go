package workloadobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeTransport serves every cluster from one httptest server standing in for
// the apiserver, and records which cluster was asked for.
type fakeTransport struct {
	server    *httptest.Server
	clusterID string
}

func (f *fakeTransport) HTTPClient(clusterID string) (*http.Client, *url.URL, error) {
	f.clusterID = clusterID
	base, err := url.Parse(f.server.URL)
	return f.server.Client(), base, err
}

func newFakeAPIServer(t *testing.T, handler http.HandlerFunc) (*fakeTransport, *http.Request, *string) {
	t.Helper()
	var got http.Request
	var gotQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r.Clone(context.Background())
		gotQuery = r.URL.RawQuery
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return &fakeTransport{server: server}, &got, &gotQuery
}

var (
	testLogsTarget    = ProxyTarget{Namespace: "monitoring", Service: "victorialogs", Port: "9428"}
	testMetricsTarget = ProxyTarget{Namespace: "monitoring", Service: "prometheus", Port: "9090"}
)

func TestVictoriaLogs_queryGoesThroughTheServiceProxyOfTheClusterAndReturnsLinesOldestFirst(t *testing.T) {
	// Arrange
	transport, req, rawQuery := newFakeAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		// VictoriaLogs returns the sorted-descending page newest first.
		_, _ = w.Write([]byte(`{"_time":"2026-10-06T11:59:02Z","_msg":"second","pod":"api-1","container":"app"}` + "\n" +
			`{"_time":"2026-10-06T11:59:01Z","_msg":"first","pod":"api-1","container":"app"}` + "\n"))
	})
	logs := NewVictoriaLogs(transport, testLogsTarget)

	// Act
	lines, err := logs.Query(context.Background(), "c2", LogQuery{
		Filter: `namespace:="env-x"`, Start: testNow.Add(-time.Hour), End: testNow, Limit: 2,
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "c2", transport.clusterID)
	require.Equal(t, "/api/v1/namespaces/monitoring/services/victorialogs:9428/proxy/select/logsql/query", req.URL.Path)
	q, err := url.ParseQuery(*rawQuery)
	require.NoError(t, err)
	require.Equal(t, `namespace:="env-x" | sort by (_time) desc limit 2`, q.Get("query"))
	require.Equal(t, "2026-10-06T11:00:00Z", q.Get("start"))
	require.Equal(t, "2026-10-06T12:00:00Z", q.Get("end"))
	require.Len(t, lines, 2)
	require.Equal(t, "first", lines[0].Message)
	require.Equal(t, "second", lines[1].Message)
	require.Equal(t, "api-1", lines[0].Pod)
	require.Equal(t, "app", lines[0].Container)
	require.Equal(t, time.Date(2026, 10, 6, 11, 59, 1, 0, time.UTC), lines[0].Time)
}

func TestVictoriaLogs_queryReturnsNoLinesForAnEmptyBody(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(http.ResponseWriter, *http.Request) {})

	// Act
	lines, err := NewVictoriaLogs(transport, testLogsTarget).Query(context.Background(), "c", LogQuery{Filter: "f", Start: testNow.Add(-time.Hour), End: testNow, Limit: 1})

	// Assert
	require.NoError(t, err)
	require.Empty(t, lines)
}

func TestVictoriaLogs_aBackendFailureIsUnavailableAndHidesTheBody(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal secret detail", http.StatusBadGateway)
	})

	// Act
	_, err := NewVictoriaLogs(transport, testLogsTarget).Query(context.Background(), "c", LogQuery{Filter: "f", Start: testNow.Add(-time.Hour), End: testNow, Limit: 1})

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
	require.NotContains(t, err.Error(), "secret")
}

func TestVictoriaLogs_anUnknownClusterIsUnavailable(t *testing.T) {
	// Arrange
	logs := NewVictoriaLogs(failingTransport{}, testLogsTarget)

	// Act
	_, err := logs.Query(context.Background(), "gone", LogQuery{Filter: "f", Start: testNow.Add(-time.Hour), End: testNow, Limit: 1})

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
}

type failingTransport struct{}

func (failingTransport) HTTPClient(string) (*http.Client, *url.URL, error) {
	return nil, nil, errUnknownClusterForTest
}

var errUnknownClusterForTest = &testError{"unknown cluster"}

type testError struct{ s string }

func (e *testError) Error() string { return e.s }

func TestVictoriaLogs_tailStreamsLinesUntilTheContextEnds(t *testing.T) {
	// Arrange
	transport, req, rawQuery := newFakeAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		flusher := w.(http.Flusher)
		_, _ = w.Write([]byte(`{"_time":"2026-10-06T12:00:01Z","_msg":"a","pod":"p","container":"c"}` + "\n"))
		flusher.Flush()
		_, _ = w.Write([]byte(`{"_time":"2026-10-06T12:00:02Z","_msg":"b","pod":"p","container":"c"}` + "\n"))
		flusher.Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got []string

	// Act
	err := NewVictoriaLogs(transport, testLogsTarget).Tail(ctx, "c", `namespace:="env-x"`, 30*time.Second, func(l LogLine) error {
		got = append(got, l.Message)
		if len(got) == 2 {
			cancel()
		}
		return nil
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b"}, got)
	require.True(t, strings.HasSuffix(req.URL.Path, "/proxy/select/logsql/tail"))
	q, _ := url.ParseQuery(*rawQuery)
	require.Equal(t, `namespace:="env-x"`, q.Get("query"))
	require.Equal(t, "30000ms", q.Get("start_offset"))
}

func TestPrometheus_queryRangeReturnsThePointsOfTheFirstSeriesAndDropsNaN(t *testing.T) {
	// Arrange
	transport, req, rawQuery := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[1790000000,"1.5"],[1790000060,"NaN"],[1790000120,"2"]]}]}}`))
	})
	prom := NewPrometheus(transport, testMetricsTarget)

	// Act
	points, err := prom.QueryRange(context.Background(), "c1", "up", testNow.Add(-time.Hour), testNow, time.Minute)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "c1", transport.clusterID)
	require.Equal(t, "/api/v1/namespaces/monitoring/services/prometheus:9090/proxy/api/v1/query_range", req.URL.Path)
	q, _ := url.ParseQuery(*rawQuery)
	require.Equal(t, "up", q.Get("query"))
	require.Equal(t, "60", q.Get("step"))
	require.Equal(t, []MetricPoint{
		{Time: time.Unix(1790000000, 0).UTC(), Value: 1.5},
		{Time: time.Unix(1790000120, 0).UTC(), Value: 2},
	}, points)
}

func TestPrometheus_aSeriesWithNoSamplesIsAnEmptyResult(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	})

	// Act
	points, err := NewPrometheus(transport, testMetricsTarget).QueryRange(context.Background(), "c", "up", testNow.Add(-time.Hour), testNow, time.Minute)

	// Assert
	require.NoError(t, err)
	require.Empty(t, points)
}

func TestPrometheus_anErrorStatusIsUnavailable(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"parse error at char 5"}`))
	})

	// Act
	_, err := NewPrometheus(transport, testMetricsTarget).QueryRange(context.Background(), "c", "up", testNow.Add(-time.Hour), testNow, time.Minute)

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
	require.NotContains(t, err.Error(), "parse error")
}

func TestVictoriaLogs_aBodyOverTheTotalCapIsUnavailable(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		line := `{"_time":"2026-10-06T11:59:01Z","_msg":"` + strings.Repeat("x", 1<<16) + `"}` + "\n"
		for written := 0; written <= maxLogBodyBytes; written += len(line) {
			_, _ = w.Write([]byte(line))
		}
	})

	// Act
	_, err := NewVictoriaLogs(transport, testLogsTarget).Query(context.Background(), "c", LogQuery{Filter: "f", Start: testNow.Add(-time.Hour), End: testNow, Limit: 1000})

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
}

func TestProxyGet_doesNotFollowRedirectsWithTheClusterCredential(t *testing.T) {
	// Arrange
	var followed bool
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})

	// Act
	_, err := NewPrometheus(&noRedirectTransport{transport}, testMetricsTarget).QueryRange(context.Background(), "c", "up", testNow.Add(-time.Hour), testNow, time.Minute)

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
	require.False(t, followed)
}

// noRedirectTransport applies what RegistryTransport does to its clients.
type noRedirectTransport struct{ inner *fakeTransport }

func (n *noRedirectTransport) HTTPClient(id string) (*http.Client, *url.URL, error) {
	c, base, err := n.inner.HTTPClient(id)
	if err != nil {
		return nil, nil, err
	}
	return withoutRedirects(c), base, nil
}

func TestProxyGet_errorsDoNotCarryTheRequestURL(t *testing.T) {
	// Arrange: a server that is gone, so client.Do fails with a *url.Error.
	transport, _, _ := newFakeAPIServer(t, func(http.ResponseWriter, *http.Request) {})
	transport.server.Close()

	// Act
	_, err := NewVictoriaLogs(transport, testLogsTarget).Query(context.Background(), "c", LogQuery{Filter: `_msg:~"secret-text"`, Start: testNow.Add(-time.Hour), End: testNow, Limit: 1})

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
	require.NotContains(t, err.Error(), "secret-text")
}

func TestPrometheus_keepsMillisecondPrecisionOfSampleTimes(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"values":[[1700000000.123,"1"]]}]}}`))
	})

	// Act
	points, err := NewPrometheus(transport, testMetricsTarget).QueryRange(context.Background(), "c", "up", testNow.Add(-time.Hour), testNow, time.Minute)

	// Assert
	require.NoError(t, err)
	require.Equal(t, time.UnixMilli(1700000000123).UTC(), points[0].Time)
}

func TestProxyGet_keepsTheContextCauseOfACancelledCall(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(http.ResponseWriter, *http.Request) {})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	_, err := NewVictoriaLogs(transport, testLogsTarget).Query(ctx, "c", LogQuery{Filter: "f", Start: testNow.Add(-time.Hour), End: testNow, Limit: 1})

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
	require.ErrorIs(t, err, context.Canceled)
}

func TestPrometheus_queryInstantReturnsTheFirstSeriesValue(t *testing.T) {
	// Arrange
	transport, req, rawQuery := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1790000000.5,"42"]}]}}`))
	})

	// Act
	sample, ok, err := NewPrometheus(transport, testMetricsTarget).QueryInstant(context.Background(), "c1", "sum(up)")

	// Assert
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "c1", transport.clusterID)
	require.Equal(t, "/api/v1/namespaces/monitoring/services/prometheus:9090/proxy/api/v1/query", req.URL.Path)
	q, _ := url.ParseQuery(*rawQuery)
	require.Equal(t, "sum(up)", q.Get("query"))
	require.Equal(t, MetricPoint{Time: time.UnixMilli(1790000000500).UTC(), Value: 42}, sample)
}

func TestPrometheus_queryInstantOfNothingIsNotOK(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	})

	// Act
	_, ok, err := NewPrometheus(transport, testMetricsTarget).QueryInstant(context.Background(), "c", "up")

	// Assert
	require.NoError(t, err)
	require.False(t, ok)
}

func TestPrometheus_queryInstantOfNaNIsNotOK(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1790000000,"NaN"]}]}}`))
	})

	// Act
	_, ok, err := NewPrometheus(transport, testMetricsTarget).QueryInstant(context.Background(), "c", "up")

	// Assert
	require.NoError(t, err)
	require.False(t, ok)
}

func TestPrometheus_queryInstantErrorStatusIsUnavailable(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"error","error":"boom"}`))
	})

	// Act
	_, _, err := NewPrometheus(transport, testMetricsTarget).QueryInstant(context.Background(), "c", "up")

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
	require.NotContains(t, err.Error(), "boom")
}
