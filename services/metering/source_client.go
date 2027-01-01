// Package metering is Metering Service (ADR-0123): it collects per-project
// usage from the UsageSourceService implementations, stores hourly buckets in
// Postgres and serves them. This file is the client side of UsageSourceService.
package metering

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

var (
	// ErrMeterNotSupported means a meter was asked for that the source did not
	// declare for that RPC kind. Nothing is sent to the source.
	ErrMeterNotSupported = errors.New("metering: meter not declared by source for this kind")
	// ErrUnexpectedSourceResponse means the source answered with something it
	// did not declare (design 8: the call is recorded failed, nothing is written).
	ErrUnexpectedSourceResponse = errors.New("metering: unexpected source response")
)

// MeterKind is which RPC a meter is fetched with.
type MeterKind int

const (
	MeterSnapshot MeterKind = iota + 1
	MeterInterval
)

// SnapshotValue is one project's latest value for a snapshot meter.
type SnapshotValue struct {
	ProjectID string
	Meter     string
	Value     float64
	Unit      string
}

// Snapshot is a source's latest measurement. MeasuredAt is the source's own
// measurement time, used to avoid counting one measurement twice.
type Snapshot struct {
	Values     []SnapshotValue
	MeasuredAt time.Time
}

// IntervalValue is one project's usage of a meter over a requested window.
type IntervalValue struct {
	ProjectID string
	ClusterID string
	Service   string
	Meter     string
	Quantity  float64
	Unit      string
}

// PartialFailure is a cluster a multi-cluster source could not read.
type PartialFailure struct {
	ClusterID string
	Reason    string
}

// IntervalUsage is the answer for one window.
type IntervalUsage struct {
	Values          []IntervalValue
	PartialFailures []PartialFailure
	// Retentions is the Prometheus retention per cluster, for the clusters the
	// source could report it for.
	Retentions map[string]time.Duration
}

// UsageSource is what the collector needs from one usage source.
type UsageSource interface {
	SupportedMeters(ctx context.Context) (map[string]MeterKind, error)
	Snapshot(ctx context.Context, meters []string) (Snapshot, error)
	Interval(ctx context.Context, meters []string, start, end time.Time) (IntervalUsage, error)
}

// SourceClient adapts a UsageSourceServiceClient to UsageSource. It only calls
// meters the source declared (ListSupportedMeters) with the declared kind, and
// follows pagination.
type SourceClient struct {
	rpc meteringv1.UsageSourceServiceClient
}

// NewSourceClient wires a SourceClient.
func NewSourceClient(rpc meteringv1.UsageSourceServiceClient) *SourceClient {
	return &SourceClient{rpc: rpc}
}

var _ UsageSource = (*SourceClient)(nil)

func (c *SourceClient) SupportedMeters(ctx context.Context) (map[string]MeterKind, error) {
	resp, err := c.rpc.ListSupportedMeters(ctx, &meteringv1.ListSupportedMetersRequest{})
	if err != nil {
		return nil, fmt.Errorf("metering: list supported meters: %w", err)
	}
	kinds := make(map[string]MeterKind, len(resp.Meters))
	for _, m := range resp.Meters {
		switch m.Kind {
		case meteringv1.MeterKind_METER_KIND_SNAPSHOT:
			kinds[m.Meter] = MeterSnapshot
		case meteringv1.MeterKind_METER_KIND_INTERVAL:
			kinds[m.Meter] = MeterInterval
		default:
			return nil, fmt.Errorf("%w: meter %q has kind %v", ErrUnexpectedSourceResponse, m.Meter, m.Kind)
		}
	}
	return kinds, nil
}

// requireKind checks every meter is declared with kind.
func (c *SourceClient) requireKind(ctx context.Context, meters []string, kind MeterKind) error {
	declared, err := c.SupportedMeters(ctx)
	if err != nil {
		return err
	}
	for _, m := range meters {
		if declared[m] != kind {
			return fmt.Errorf("%w: %q", ErrMeterNotSupported, m)
		}
	}
	return nil
}

func (c *SourceClient) Snapshot(ctx context.Context, meters []string) (Snapshot, error) {
	if err := c.requireKind(ctx, meters, MeterSnapshot); err != nil {
		return Snapshot{}, err
	}
	asked := stringSet(meters)
	var out Snapshot
	token := ""
	for {
		resp, err := c.rpc.GetSnapshot(ctx, &meteringv1.GetSnapshotRequest{Meters: meters, PageToken: token})
		if err != nil {
			return Snapshot{}, fmt.Errorf("metering: get snapshot: %w", err)
		}
		for _, v := range resp.Values {
			if !asked[v.Meter] {
				return Snapshot{}, fmt.Errorf("%w: snapshot value for meter %q was not requested", ErrUnexpectedSourceResponse, v.Meter)
			}
			out.Values = append(out.Values, SnapshotValue{ProjectID: v.ProjectId, Meter: v.Meter, Value: v.Value, Unit: v.Unit})
		}
		if resp.MeasureTime == nil {
			return Snapshot{}, fmt.Errorf("%w: snapshot without measured_at", ErrUnexpectedSourceResponse)
		}
		out.MeasuredAt = resp.MeasureTime.AsTime()
		if resp.NextPageToken == "" {
			return out, nil
		}
		token = resp.NextPageToken
	}
}

func (c *SourceClient) Interval(ctx context.Context, meters []string, start, end time.Time) (IntervalUsage, error) {
	if err := c.requireKind(ctx, meters, MeterInterval); err != nil {
		return IntervalUsage{}, err
	}
	asked := stringSet(meters)
	var out IntervalUsage
	token := ""
	for {
		resp, err := c.rpc.GetIntervalUsage(ctx, &meteringv1.GetIntervalUsageRequest{
			Meters: meters, StartTime: timestamppb.New(start), EndTime: timestamppb.New(end), PageToken: token,
		})
		if err != nil {
			return IntervalUsage{}, fmt.Errorf("metering: get interval usage: %w", err)
		}
		for _, v := range resp.Values {
			if !asked[v.Meter] {
				return IntervalUsage{}, fmt.Errorf("%w: interval value for meter %q was not requested", ErrUnexpectedSourceResponse, v.Meter)
			}
			out.Values = append(out.Values, IntervalValue{
				ProjectID: v.ProjectId, ClusterID: v.ClusterId, Service: v.Service,
				Meter: v.Meter, Quantity: v.Quantity, Unit: v.Unit,
			})
		}
		for _, f := range resp.PartialFailures {
			out.PartialFailures = append(out.PartialFailures, PartialFailure{ClusterID: f.ClusterId, Reason: f.Reason})
		}
		for _, r := range resp.ClusterRetentions {
			if out.Retentions == nil {
				out.Retentions = map[string]time.Duration{}
			}
			out.Retentions[r.ClusterId] = time.Duration(r.RetentionSeconds) * time.Second
		}
		if resp.NextPageToken == "" {
			return out, nil
		}
		token = resp.NextPageToken
	}
}

func stringSet(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, s := range items {
		set[s] = true
	}
	return set
}
