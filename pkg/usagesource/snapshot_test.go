package usagesource_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/usagesource"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

var measured = time.Date(2026, 10, 22, 10, 3, 0, 0, time.UTC)

func newSnapshot(latest func(context.Context) (map[string]int64, time.Time, error)) usagesource.Backend {
	return usagesource.NewSnapshotBackend("registry_storage", "bytes", latest)
}

func TestSnapshotBackend_declaresOneSnapshotMeter(t *testing.T) {
	// Arrange
	b := newSnapshot(nil)

	// Act
	meters := b.SupportedMeters()

	// Assert
	require.Len(t, meters, 1)
	require.Equal(t, "registry_storage", meters[0].GetMeter())
	require.Equal(t, meteringv1.MeterKind_METER_KIND_SNAPSHOT, meters[0].GetKind())
}

func TestSnapshotBackend_Snapshot_returnsTheLatestMeasurementWithItsTime(t *testing.T) {
	// Arrange
	b := newSnapshot(func(context.Context) (map[string]int64, time.Time, error) {
		return map[string]int64{"p2": 20, "p1": 10}, measured, nil
	})

	// Act
	resp, err := b.Snapshot(context.Background(), []string{"registry_storage"}, 0, "")

	// Assert
	require.NoError(t, err)
	require.True(t, measured.Equal(resp.GetMeasureTime().AsTime()))
	require.Empty(t, resp.GetNextPageToken())
	require.Len(t, resp.GetValues(), 2)
	require.Equal(t, "p1", resp.GetValues()[0].GetProjectId(), "values are ordered by project id")
	require.Equal(t, "registry_storage", resp.GetValues()[0].GetMeter())
	require.Equal(t, "bytes", resp.GetValues()[0].GetUnit())
	require.InDelta(t, 10, resp.GetValues()[0].GetValue(), 0)
}

func TestSnapshotBackend_Snapshot_pagesThroughEveryProjectOnce(t *testing.T) {
	// Arrange
	usage := map[string]int64{}
	for i := range 7 {
		usage[fmt.Sprintf("p%02d", i)] = int64(i)
	}
	b := newSnapshot(func(context.Context) (map[string]int64, time.Time, error) { return usage, measured, nil })

	// Act
	var seen []string
	token := ""
	for pages := 0; ; pages++ {
		require.Less(t, pages, 10, "paging must terminate")
		resp, err := b.Snapshot(context.Background(), []string{"registry_storage"}, 3, token)
		require.NoError(t, err)
		for _, v := range resp.GetValues() {
			seen = append(seen, v.GetProjectId())
		}
		if token = resp.GetNextPageToken(); token == "" {
			break
		}
	}

	// Assert
	require.Len(t, seen, 7)
	require.IsIncreasing(t, seen)
}

func TestSnapshotBackend_Snapshot_rejectsATokenItDidNotIssue(t *testing.T) {
	// Arrange
	b := newSnapshot(func(context.Context) (map[string]int64, time.Time, error) { return nil, measured, nil })

	// Act
	_, err := b.Snapshot(context.Background(), []string{"registry_storage"}, 0, "***not-a-token***")

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestSnapshotBackend_Snapshot_isUnavailableWhenNothingWasMeasuredYet(t *testing.T) {
	// Arrange: a zero time means the first scan has not finished.
	b := newSnapshot(func(context.Context) (map[string]int64, time.Time, error) { return nil, time.Time{}, nil })

	// Act
	_, err := b.Snapshot(context.Background(), []string{"registry_storage"}, 0, "")

	// Assert: an empty-but-measured result is not an error, an unmeasured one is.
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

func TestSnapshotBackend_Snapshot_emptyButMeasuredIsNotAnError(t *testing.T) {
	// Arrange
	b := newSnapshot(func(context.Context) (map[string]int64, time.Time, error) { return map[string]int64{}, measured, nil })

	// Act
	resp, err := b.Snapshot(context.Background(), []string{"registry_storage"}, 0, "")

	// Assert
	require.NoError(t, err)
	require.Empty(t, resp.GetValues())
	require.True(t, measured.Equal(resp.GetMeasureTime().AsTime()))
}

func TestSnapshotBackend_Snapshot_propagatesALatestError(t *testing.T) {
	// Arrange
	b := newSnapshot(func(context.Context) (map[string]int64, time.Time, error) {
		return nil, time.Time{}, fmt.Errorf("boom")
	})

	// Act
	_, err := b.Snapshot(context.Background(), []string{"registry_storage"}, 0, "")

	// Assert
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

func TestSnapshotBackend_Interval_isNotSupported(t *testing.T) {
	// Arrange
	b := newSnapshot(nil)

	// Act
	_, err := b.Interval(context.Background(), []string{"registry_storage"}, measured, measured.Add(time.Hour), 0, "")

	// Assert
	require.Error(t, err)
}
