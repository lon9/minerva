package workloadobs

import (
	"context"
	"errors"
	"io"
	"iter"
	"math"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	"github.com/lon9/minerva/sdk/go/internal/follow"
)

// Workload identifies the workload whose logs or metrics are read. The server
// verifies EnvironmentID belongs to ProjectID and authorizes on ProjectID.
type Workload struct {
	ProjectID     string
	EnvironmentID string
	Kind          workloadobsv1.WorkloadKind
	ID            string
}

// LogsOptions holds GetWorkloadLogs' optional filters. Zero values mean "let
// the server choose", matching GetWorkloadLogsRequest's own semantics.
type LogsOptions struct {
	// Start and End bound the time range; a zero time is omitted. End is
	// ignored by the server when Follow is set.
	Start, End time.Time
	// Limit is the maximum number of lines; 0 uses the server default.
	Limit int32
	// Pod and Container are exact matches; empty matches all.
	Pod, Container string
	// Contains is a case-sensitive substring of the log line.
	Contains string
	// MinLevel keeps only lines at this level or above, as read from the text of
	// each line; unspecified keeps every line.
	MinLevel workloadobsv1.LogLevel
	// Follow keeps the stream open for new lines up to the server's limit.
	Follow bool
}

// GetWorkloadLogs lazily yields the workload's log entries in ascending time
// order. Ranging stops the stream by breaking out of the loop or cancelling
// ctx. With opts.Follow, a stream the server ends (the access token expired) is
// followed again from 30s before the newest entry, without yielding an entry twice.
func (c *Client) GetWorkloadLogs(ctx context.Context, w Workload, opts LogsOptions) iter.Seq2[*workloadobsv1.LogEntry, error] {
	return func(yield func(*workloadobsv1.LogEntry, error) bool) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()

		req := &workloadobsv1.GetWorkloadLogsRequest{
			ProjectId:     w.ProjectID,
			EnvironmentId: w.EnvironmentID,
			WorkloadKind:  w.Kind,
			WorkloadId:    w.ID,
			StartTime:     optionalTimestamp(opts.Start),
			EndTime:       optionalTimestamp(opts.End),
			Limit:         opts.Limit,
			Pod:           opts.Pod,
			Container:     opts.Container,
			Contains:      opts.Contains,
			MinLevel:      opts.MinLevel,
			Follow:        opts.Follow,
		}
		var recent recentEntries
		stopped := false
		open := func() (bool, error) {
			stream, err := c.svc.GetWorkloadLogs(ctx, req)
			if err != nil {
				return false, err
			}
			replayed, received := recent.replayed(), false
			for {
				entry, err := stream.Recv()
				if err == io.EOF {
					return received, nil
				}
				if err != nil {
					// The next stream reads the last seconds again and all that followed:
					// opts.Limit is for the first read, and the server caps the number.
					req.Limit = math.MaxInt32
					if start := recent.start(); start != nil {
						req.StartTime = start
					}
					return received, err
				}
				if replayed.take(entry) {
					continue
				}
				received = true
				recent.add(entry)
				if !yield(entry, nil) {
					stopped = true
					return received, nil
				}
			}
		}
		var err error
		if opts.Follow {
			err = follow.Run(ctx, open)
		} else {
			_, err = open()
		}
		if err != nil && !stopped {
			yield(nil, err)
		}
	}
}

// QueryWorkloadLogs returns the workload's most recent log entries (at most
// opts.Limit, newest kept) in ascending time order as one response. Unlike
// GetWorkloadLogs it cannot follow: opts.Follow is rejected before any RPC.
func (c *Client) QueryWorkloadLogs(ctx context.Context, w Workload, opts LogsOptions) ([]*workloadobsv1.LogEntry, error) {
	if opts.Follow {
		return nil, errors.New("workloadobs: QueryWorkloadLogs cannot follow; use GetWorkloadLogs")
	}
	resp, err := c.svc.QueryWorkloadLogs(ctx, &workloadobsv1.QueryWorkloadLogsRequest{
		ProjectId:     w.ProjectID,
		EnvironmentId: w.EnvironmentID,
		WorkloadKind:  w.Kind,
		WorkloadId:    w.ID,
		StartTime:     optionalTimestamp(opts.Start),
		EndTime:       optionalTimestamp(opts.End),
		Limit:         opts.Limit,
		Pod:           opts.Pod,
		Container:     opts.Container,
		Contains:      opts.Contains,
		MinLevel:      opts.MinLevel,
	})
	if err != nil {
		return nil, err
	}
	return resp.Entries, nil
}

// GetWorkloadMetrics returns one fixed metric series over [start, end]. A zero
// step lets the server choose one from the range; the server enforces its
// own range and step bounds.
func (c *Client) GetWorkloadMetrics(ctx context.Context, w Workload, metric workloadobsv1.WorkloadMetric, start, end time.Time, step time.Duration) ([]*workloadobsv1.MetricPoint, error) {
	resp, err := c.svc.GetWorkloadMetrics(ctx, &workloadobsv1.GetWorkloadMetricsRequest{
		ProjectId:     w.ProjectID,
		EnvironmentId: w.EnvironmentID,
		WorkloadKind:  w.Kind,
		WorkloadId:    w.ID,
		Metric:        metric,
		StartTime:     timestamppb.New(start),
		EndTime:       timestamppb.New(end),
		StepSeconds:   int32(step / time.Second),
	})
	if err != nil {
		return nil, err
	}
	return resp.Points, nil
}

func optionalTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}
