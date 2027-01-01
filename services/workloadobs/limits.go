package workloadobs

import (
	"fmt"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
)

// maxMetricPoints bounds the points of one series, which is also Prometheus's
// own limit for a range query (11,000).
const maxMetricPoints = 11000

// Limits bound what one request may cost (workload-observability-design.md
// 9章). The defaults are the initial values decided on 2026-10-03; every field
// is configurable because they are to be re-measured in spike 15.
type Limits struct {
	// LogDefaultLines is the line count when a request gives none; LogMaxLines
	// is the most one request may return.
	LogDefaultLines int
	LogMaxLines     int
	// LogDefaultRange is the window when a request gives no start; LogMaxRange
	// is the widest start-to-end span.
	LogDefaultRange time.Duration
	LogMaxRange     time.Duration
	// QueryTimeout bounds one backend call (not a follow stream).
	QueryTimeout time.Duration
	// FollowMaxDuration ends a follow stream; FollowPerProject caps the
	// streams one Project holds open at once.
	FollowMaxDuration time.Duration
	FollowPerProject  int
	// MetricsMaxRange is the widest start-to-end span; MetricsMinStep the
	// smallest sample interval.
	MetricsMaxRange time.Duration
	MetricsMinStep  time.Duration
}

// DefaultLimits returns the design's initial values.
func DefaultLimits() Limits {
	return Limits{
		LogDefaultLines:   100,
		LogMaxLines:       1000,
		LogDefaultRange:   time.Hour,
		LogMaxRange:       24 * time.Hour,
		QueryTimeout:      10 * time.Second,
		FollowMaxDuration: 15 * time.Minute,
		FollowPerProject:  5,
		MetricsMaxRange:   7 * 24 * time.Hour,
		MetricsMinStep:    15 * time.Second,
	}
}

// logWindow is how far from now a log time may be. It is far wider than the
// 7-day retention; it only keeps nonsense (year 1 or 9999) from reaching the
// backend as a malformed timestamp.
const logWindow = 31 * 24 * time.Hour

// logRange resolves the log time window. A missing end is now and a missing
// start is LogDefaultRange before end.
func (l Limits) logRange(start, end *timestamppb.Timestamp, now time.Time) (time.Time, time.Time, error) {
	to := now
	if end != nil {
		to = end.AsTime()
	}
	from := to.Add(-l.LogDefaultRange)
	if start != nil {
		from = start.AsTime()
	}
	if from.Before(now.Add(-logWindow)) || to.After(now.Add(logWindow)) {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: the time range is outside the retention window", ErrInvalidArgument)
	}
	if !to.After(from) {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: end must be after start", ErrInvalidArgument)
	}
	if to.Sub(from) > l.LogMaxRange {
		return time.Time{}, time.Time{}, fmt.Errorf("%w: the time range may be at most %s", ErrInvalidArgument, l.LogMaxRange)
	}
	return from, to, nil
}

// followStart moves a follow's start up to the widest range one read may span.
// A follow that is opened again starts from its last line, which a quiet
// workload may have written longer ago than that.
func (l Limits) followStart(start *timestamppb.Timestamp, now time.Time) *timestamppb.Timestamp {
	if oldest := now.Add(-l.LogMaxRange); start != nil && start.AsTime().Before(oldest) {
		return timestamppb.New(oldest)
	}
	return start
}

// logLimit resolves the line count: the default for an unset or negative
// request, and never more than LogMaxLines.
func (l Limits) logLimit(requested int32) int {
	switch {
	case requested <= 0:
		return l.LogDefaultLines
	case int(requested) > l.LogMaxLines:
		return l.LogMaxLines
	}
	return int(requested)
}

// metricsStep validates the range and returns the sample interval. A zero
// requested step lets the server pick the smallest allowed one that keeps the
// series within maxMetricPoints.
func (l Limits) metricsStep(start, end time.Time, requestedSeconds int32) (time.Duration, error) {
	span := end.Sub(start)
	if span <= 0 {
		return 0, fmt.Errorf("%w: end must be after start", ErrInvalidArgument)
	}
	if span > l.MetricsMaxRange {
		return 0, fmt.Errorf("%w: the time range may be at most %s", ErrInvalidArgument, l.MetricsMaxRange)
	}
	if requestedSeconds < 0 {
		return 0, fmt.Errorf("%w: step_seconds must not be negative", ErrInvalidArgument)
	}
	if requestedSeconds == 0 {
		return max(l.MetricsMinStep, span/maxMetricPoints), nil
	}
	step := time.Duration(requestedSeconds) * time.Second
	if step < l.MetricsMinStep {
		return 0, fmt.Errorf("%w: step_seconds must be at least %d", ErrInvalidArgument, int(l.MetricsMinStep.Seconds()))
	}
	if span/step > maxMetricPoints {
		return 0, fmt.Errorf("%w: step_seconds is too small for the range (at most %d points)", ErrInvalidArgument, maxMetricPoints)
	}
	return step, nil
}
