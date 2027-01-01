package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/storage"
)

const otherUsageProject = "22222222-2222-2222-2222-222222222222"

type fakeUsageSource struct {
	usage map[string]storage.BucketUsage
	errs  map[string]error
	calls []string
}

func (f *fakeUsageSource) BucketUsage(_ context.Context, physicalName string) (storage.BucketUsage, error) {
	f.calls = append(f.calls, physicalName)
	if err := f.errs[physicalName]; err != nil {
		return storage.BucketUsage{}, err
	}
	return f.usage[physicalName], nil
}

func usageCells(src storage.BucketUsageSource) storage.CellResolver {
	return staticCells{storage.CellClient{Usage: src}}
}

func provisionedBucket(name, projectID, physical string) *paasv1beta1.Bucket {
	b := existingBucket(name, projectID)
	b.Status.PhysicalName = physical
	b.Status.Cell = paasv1beta1.DefaultStorageCell
	return b
}

func TestUsageCollector_sumsBucketsPerProject(t *testing.T) {
	// Arrange
	c := newClient(t,
		provisionedBucket("a", testProject, "bkt-a"),
		provisionedBucket("b", testProject, "bkt-b"),
		provisionedBucket("c", otherUsageProject, "bkt-c"),
	)
	src := &fakeUsageSource{usage: map[string]storage.BucketUsage{
		"bkt-a": {Objects: 2, Bytes: 100},
		"bkt-b": {Objects: 3, Bytes: 50},
		"bkt-c": {Objects: 1, Bytes: 7},
	}}
	collector := storage.NewUsageCollector(c, usageCells(src), nil)

	// Act
	got, err := collector.Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, map[string]storage.ProjectUsage{
		testProject:       {Buckets: 2, Objects: 5, Bytes: 150},
		otherUsageProject: {Buckets: 1, Objects: 1, Bytes: 7},
	}, got)
}

func TestUsageCollector_countsSoftDeletedBucketsUntilPurged(t *testing.T) {
	// Arrange
	b := provisionedBucket("a", testProject, "bkt-a")
	now := metav1.Now()
	b.Spec.DeletionRequestedAt = &now
	c := newClient(t, b)
	src := &fakeUsageSource{usage: map[string]storage.BucketUsage{"bkt-a": {Objects: 1, Bytes: 9}}}

	// Act
	got, err := storage.NewUsageCollector(c, usageCells(src), nil).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, storage.ProjectUsage{Buckets: 1, Objects: 1, Bytes: 9}, got[testProject])
}

func TestUsageCollector_skipsBucketsNotYetProvisioned(t *testing.T) {
	// Arrange
	c := newClient(t, existingBucket("pending", testProject))
	src := &fakeUsageSource{}

	// Act
	got, err := storage.NewUsageCollector(c, usageCells(src), nil).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.Empty(t, got)
	require.Empty(t, src.calls)
}

func TestUsageCollector_abortsWithoutPartialResultWhenAnyBucketFails(t *testing.T) {
	// Arrange
	c := newClient(t,
		provisionedBucket("a", testProject, "bkt-a"),
		provisionedBucket("b", testProject, "bkt-b"),
	)
	src := &fakeUsageSource{errs: map[string]error{"bkt-b": errors.New("s3 down")}}

	// Act
	got, err := storage.NewUsageCollector(c, usageCells(src), nil).Collect(context.Background())

	// Assert
	require.Error(t, err)
	require.Nil(t, got)
}

func TestUsageCollector_skipsBucketsAlreadyPurgedFromStorage(t *testing.T) {
	// Arrange: the CRD outlives the physical bucket between purge and finalizer removal.
	c := newClient(t,
		provisionedBucket("gone", testProject, "bkt-gone"),
		provisionedBucket("live", testProject, "bkt-live"),
	)
	src := &fakeUsageSource{
		usage: map[string]storage.BucketUsage{"bkt-live": {Objects: 1, Bytes: 3}},
		errs:  map[string]error{"bkt-gone": storage.ErrPhysicalBucketNotFound},
	}

	// Act
	got, err := storage.NewUsageCollector(c, usageCells(src), nil).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, storage.ProjectUsage{Buckets: 1, Objects: 1, Bytes: 3}, got[testProject])
}

func TestUsageCollector_refreshKeepsPreviousSnapshotOnFailure(t *testing.T) {
	// Arrange
	c := newClient(t, provisionedBucket("a", testProject, "bkt-a"))
	src := &fakeUsageSource{usage: map[string]storage.BucketUsage{"bkt-a": {Objects: 1, Bytes: 5}}}
	collector := storage.NewUsageCollector(c, usageCells(src), nil)
	reader := sdkmetric.NewManualReader()
	require.NoError(t, collector.Register(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")))
	require.NoError(t, collector.Refresh(context.Background()))
	src.errs = map[string]error{"bkt-a": errors.New("s3 down")}

	// Act
	err := collector.Refresh(context.Background())

	// Assert
	require.Error(t, err)
	require.Equal(t, map[string]int64{testProject: 5}, gaugeByProject(t, reader, "storage_project_bytes"))
}

func TestUsageCollector_registersPerProjectGauges(t *testing.T) {
	// Arrange
	c := newClient(t, provisionedBucket("a", testProject, "bkt-a"))
	src := &fakeUsageSource{usage: map[string]storage.BucketUsage{"bkt-a": {Objects: 4, Bytes: 40}}}
	collector := storage.NewUsageCollector(c, usageCells(src), nil)
	reader := sdkmetric.NewManualReader()
	require.NoError(t, collector.Register(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")))

	// Act
	require.NoError(t, collector.Refresh(context.Background()))

	// Assert
	require.Equal(t, map[string]int64{testProject: 1}, gaugeByProject(t, reader, "storage_project_buckets"))
	require.Equal(t, map[string]int64{testProject: 4}, gaugeByProject(t, reader, "storage_project_objects"))
	require.Equal(t, map[string]int64{testProject: 40}, gaugeByProject(t, reader, "storage_project_bytes"))
}

func gaugeByProject(t *testing.T, reader sdkmetric.Reader, name string) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	out := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			for _, dp := range m.Data.(metricdata.Gauge[int64]).DataPoints {
				id, _ := dp.Attributes.Value("project_id")
				out[id.AsString()] = dp.Value
			}
		}
	}
	return out
}

func TestUsageCollector_LatestReportsTheLastScanAndItsTime(t *testing.T) {
	// Arrange
	c := newClient(t,
		provisionedBucket("a", testProject, "bkt-a"),
		provisionedBucket("b", otherUsageProject, "bkt-b"),
	)
	src := &fakeUsageSource{usage: map[string]storage.BucketUsage{"bkt-a": {Bytes: 100}, "bkt-b": {Bytes: 7}}}
	collector := storage.NewUsageCollector(c, usageCells(src), nil)
	scanned := time.Date(2026, 10, 22, 10, 3, 0, 0, time.UTC)
	collector.SetClock(func() time.Time { return scanned })

	// Act
	_, beforeScan, _ := collector.Latest(context.Background())
	require.NoError(t, collector.Refresh(context.Background()))
	bytes, measuredAt, err := collector.Latest(context.Background())

	// Assert
	require.NoError(t, err)
	require.True(t, beforeScan.IsZero(), "nothing is measured before the first scan")
	require.True(t, scanned.Equal(measuredAt))
	require.Equal(t, map[string]int64{testProject: 100, otherUsageProject: 7}, bytes)
}

func TestUsageCollector_LatestDoesNotScan(t *testing.T) {
	// Arrange: listing every object version is expensive, so the RPC must not trigger it.
	c := newClient(t, provisionedBucket("a", testProject, "bkt-a"))
	src := &fakeUsageSource{usage: map[string]storage.BucketUsage{"bkt-a": {Bytes: 1}}}
	collector := storage.NewUsageCollector(c, usageCells(src), nil)
	require.NoError(t, collector.Refresh(context.Background()))
	scans := len(src.calls)

	// Act
	for range 5 {
		_, _, err := collector.Latest(context.Background())
		require.NoError(t, err)
	}

	// Assert
	require.Equal(t, scans, len(src.calls))
}

func TestUsageCollector_LatestKeepsThePreviousMeasurementWhenARefreshFails(t *testing.T) {
	// Arrange
	c := newClient(t, provisionedBucket("a", testProject, "bkt-a"))
	src := &fakeUsageSource{usage: map[string]storage.BucketUsage{"bkt-a": {Bytes: 100}}}
	collector := storage.NewUsageCollector(c, usageCells(src), nil)
	first := time.Date(2026, 10, 22, 10, 0, 0, 0, time.UTC)
	collector.SetClock(func() time.Time { return first })
	require.NoError(t, collector.Refresh(context.Background()))
	collector.SetClock(func() time.Time { return first.Add(15 * time.Minute) })
	src.errs = map[string]error{"bkt-a": errors.New("s3 down")}

	// Act
	require.Error(t, collector.Refresh(context.Background()))
	bytes, measuredAt, err := collector.Latest(context.Background())

	// Assert: stale values keep their own time so Metering can see they are old.
	require.NoError(t, err)
	require.True(t, first.Equal(measuredAt))
	require.Equal(t, int64(100), bytes[testProject])
}
