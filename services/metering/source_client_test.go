package metering

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

// fakeSourceRPC is a hand-written UsageSourceServiceClient. Pages are served
// from snapshotPages / intervalPages by page_token index.
type fakeSourceRPC struct {
	meters        []*meteringv1.SupportedMeter
	listErr       error
	snapshotPages []*meteringv1.GetSnapshotResponse
	intervalPages []*meteringv1.GetIntervalUsageResponse

	snapshotCalls []*meteringv1.GetSnapshotRequest
	intervalCalls []*meteringv1.GetIntervalUsageRequest
}

func (f *fakeSourceRPC) ListSupportedMeters(context.Context, *meteringv1.ListSupportedMetersRequest, ...grpc.CallOption) (*meteringv1.ListSupportedMetersResponse, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return &meteringv1.ListSupportedMetersResponse{Meters: f.meters}, nil
}

func pageIndex(token string) int {
	if token == "" {
		return 0
	}
	return int(token[0] - '0')
}

func (f *fakeSourceRPC) GetSnapshot(_ context.Context, req *meteringv1.GetSnapshotRequest, _ ...grpc.CallOption) (*meteringv1.GetSnapshotResponse, error) {
	f.snapshotCalls = append(f.snapshotCalls, req)
	return f.snapshotPages[pageIndex(req.PageToken)], nil
}

func (f *fakeSourceRPC) GetIntervalUsage(_ context.Context, req *meteringv1.GetIntervalUsageRequest, _ ...grpc.CallOption) (*meteringv1.GetIntervalUsageResponse, error) {
	f.intervalCalls = append(f.intervalCalls, req)
	return f.intervalPages[pageIndex(req.PageToken)], nil
}

func registryMeters() []*meteringv1.SupportedMeter {
	return []*meteringv1.SupportedMeter{
		{Meter: "registry_storage", Kind: meteringv1.MeterKind_METER_KIND_SNAPSHOT},
		{Meter: "build", Kind: meteringv1.MeterKind_METER_KIND_INTERVAL},
	}
}

func TestSourceClient_SupportedMeters_ReturnsDeclaredKinds(t *testing.T) {
	// Arrange
	rpc := &fakeSourceRPC{meters: registryMeters()}
	client := NewSourceClient(rpc)

	// Act
	got, err := client.SupportedMeters(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("SupportedMeters: %v", err)
	}
	if got["registry_storage"] != MeterSnapshot || got["build"] != MeterInterval {
		t.Fatalf("kinds = %v", got)
	}
}

func TestSourceClient_Snapshot_FollowsPagesAndKeepsMeasuredAt(t *testing.T) {
	// Arrange
	measured := time.Date(2026, 10, 22, 10, 15, 0, 0, time.UTC)
	rpc := &fakeSourceRPC{
		meters: registryMeters(),
		snapshotPages: []*meteringv1.GetSnapshotResponse{
			{
				Values:        []*meteringv1.SnapshotValue{{ProjectId: "p1", Meter: "registry_storage", Value: 10, Unit: "bytes"}},
				MeasureTime:   timestamppb.New(measured),
				NextPageToken: "1",
			},
			{
				Values:      []*meteringv1.SnapshotValue{{ProjectId: "p2", Meter: "registry_storage", Value: 20, Unit: "bytes"}},
				MeasureTime: timestamppb.New(measured),
			},
		},
	}
	client := NewSourceClient(rpc)

	// Act
	snap, err := client.Snapshot(context.Background(), []string{"registry_storage"})

	// Assert
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Values) != 2 || snap.Values[1].ProjectID != "p2" || snap.Values[1].Value != 20 {
		t.Fatalf("values = %+v", snap.Values)
	}
	if !snap.MeasuredAt.Equal(measured) {
		t.Fatalf("MeasuredAt = %v, want %v", snap.MeasuredAt, measured)
	}
}

func TestSourceClient_Snapshot_RejectsMeterNotDeclaredAsSnapshot(t *testing.T) {
	// Arrange
	rpc := &fakeSourceRPC{meters: registryMeters()}
	client := NewSourceClient(rpc)

	for _, meter := range []string{"build", "unknown_meter"} {
		// Act
		_, err := client.Snapshot(context.Background(), []string{meter})

		// Assert
		if !errors.Is(err, ErrMeterNotSupported) {
			t.Fatalf("Snapshot(%q) err = %v, want ErrMeterNotSupported", meter, err)
		}
	}
	if len(rpc.snapshotCalls) != 0 {
		t.Fatalf("an undeclared meter must never reach the source, got %d calls", len(rpc.snapshotCalls))
	}
}

func TestSourceClient_Interval_RejectsMeterNotDeclaredAsInterval(t *testing.T) {
	// Arrange
	rpc := &fakeSourceRPC{meters: registryMeters()}
	client := NewSourceClient(rpc)
	start := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)

	// Act
	_, err := client.Interval(context.Background(), []string{"registry_storage"}, start, start.Add(time.Hour))

	// Assert
	if !errors.Is(err, ErrMeterNotSupported) {
		t.Fatalf("err = %v, want ErrMeterNotSupported", err)
	}
	if len(rpc.intervalCalls) != 0 {
		t.Fatalf("calls = %d, want 0", len(rpc.intervalCalls))
	}
}

func TestSourceClient_Interval_MergesPagesAndPartialFailures(t *testing.T) {
	// Arrange
	start := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	rpc := &fakeSourceRPC{
		meters: registryMeters(),
		intervalPages: []*meteringv1.GetIntervalUsageResponse{
			{
				Values:          []*meteringv1.IntervalValue{{ProjectId: "p1", Service: "build", Meter: "build", Quantity: 30, Unit: "seconds"}},
				PartialFailures: []*meteringv1.PartialFailure{{ClusterId: "c1", Reason: "prometheus down"}},
				NextPageToken:   "1",
			},
			{
				Values: []*meteringv1.IntervalValue{{ProjectId: "p2", ClusterId: "c2", Service: "build", Meter: "build", Quantity: 5, Unit: "seconds"}},
			},
		},
	}
	client := NewSourceClient(rpc)

	// Act
	got, err := client.Interval(context.Background(), []string{"build"}, start, end)

	// Assert
	if err != nil {
		t.Fatalf("Interval: %v", err)
	}
	if len(got.Values) != 2 || got.Values[1].ClusterID != "c2" {
		t.Fatalf("values = %+v", got.Values)
	}
	if len(got.PartialFailures) != 1 || got.PartialFailures[0].ClusterID != "c1" {
		t.Fatalf("partial failures = %+v", got.PartialFailures)
	}
	if !rpc.intervalCalls[0].StartTime.AsTime().Equal(start) || !rpc.intervalCalls[0].EndTime.AsTime().Equal(end) {
		t.Fatalf("window not forwarded: %v", rpc.intervalCalls[0])
	}
}

func TestSourceClient_Interval_RejectsValueForUndeclaredMeter(t *testing.T) {
	// Arrange: the source answers with a meter it never declared.
	start := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
	rpc := &fakeSourceRPC{
		meters: registryMeters(),
		intervalPages: []*meteringv1.GetIntervalUsageResponse{
			{Values: []*meteringv1.IntervalValue{{ProjectId: "p1", Service: "x", Meter: "surprise", Quantity: 1, Unit: "seconds"}}},
		},
	}
	client := NewSourceClient(rpc)

	// Act
	_, err := client.Interval(context.Background(), []string{"build"}, start, start.Add(time.Hour))

	// Assert
	if !errors.Is(err, ErrUnexpectedSourceResponse) {
		t.Fatalf("err = %v, want ErrUnexpectedSourceResponse", err)
	}
}

func TestSourceClient_SupportedMeters_PropagatesSourceError(t *testing.T) {
	// Arrange
	boom := errors.New("unreachable")
	client := NewSourceClient(&fakeSourceRPC{listErr: boom})

	// Act
	_, err := client.SupportedMeters(context.Background())

	// Assert
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapped %v", err, boom)
	}
}

func TestSourceClient_Interval_ReturnsClusterRetentionsFromEveryPage(t *testing.T) {
	// Arrange
	rpc := &fakeSourceRPC{
		meters: registryMeters(),
		intervalPages: []*meteringv1.GetIntervalUsageResponse{
			{ClusterRetentions: []*meteringv1.ClusterRetention{{ClusterId: "c1", RetentionSeconds: 7200}}, NextPageToken: "1"},
			{ClusterRetentions: []*meteringv1.ClusterRetention{{ClusterId: "c2", RetentionSeconds: 1296000}}},
		},
	}

	// Act
	got, err := NewSourceClient(rpc).Interval(context.Background(), []string{"build"}, time.Unix(0, 0), time.Unix(3600, 0))

	// Assert
	require.NoError(t, err)
	require.Equal(t, map[string]time.Duration{"c1": 2 * time.Hour, "c2": 15 * 24 * time.Hour}, got.Retentions)
}
