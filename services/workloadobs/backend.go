package workloadobs

import (
	"context"
	"errors"
	"time"
)

// ErrBackendUnavailable means VictoriaLogs, Prometheus or the path to them (the
// workload cluster's apiserver) did not answer usefully. The Connect layer
// returns UNAVAILABLE and logs the detail, which can name internal addresses.
var ErrBackendUnavailable = errors.New("workloadobs: observability backend unavailable")

// LogLine is one log line of a workload.
type LogLine struct {
	Time      time.Time
	Pod       string
	Container string
	Message   string
}

// LogQuery is a bounded read of the lines matching Filter, a LogsQL filter
// rendered by logFilter.
type LogQuery struct {
	Filter     string
	Start, End time.Time
	Limit      int
}

// MetricPoint is one sample of a series.
type MetricPoint struct {
	Time  time.Time
	Value float64
}

// LogSource reads a workload cluster's VictoriaLogs.
type LogSource interface {
	// Query returns at most q.Limit lines of the window, the newest ones when
	// there are more, oldest first.
	Query(ctx context.Context, clusterID string, q LogQuery) ([]LogLine, error)
	// Tail calls emit for each new line matching filter, and for those of the last
	// lookback, until ctx ends (nil error) or emit or the backend fails.
	Tail(ctx context.Context, clusterID string, filter string, lookback time.Duration, emit func(LogLine) error) error
}

// MetricSource reads a workload cluster's Prometheus.
type MetricSource interface {
	// QueryRange returns the samples of the first series the query yields,
	// without NaN samples; none if the query matches nothing.
	QueryRange(ctx context.Context, clusterID, promQL string, start, end time.Time, step time.Duration) ([]MetricPoint, error)
}
