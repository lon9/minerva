package registry

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

const (
	digestConfig = "sha256:" + "c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0"
	digestLayerA = "sha256:" + "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	digestLayerB = "sha256:" + "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	digestChild  = "sha256:" + "d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3"
)

func imageManifest(layers ...[2]any) string {
	var descs []string
	for _, l := range layers {
		descs = append(descs, fmt.Sprintf(`{"digest":%q,"size":%d}`, l[0], l[1]))
	}
	return fmt.Sprintf(`{"config":{"digest":%q,"size":10},"layers":[%s]}`, digestConfig, strings.Join(descs, ","))
}

func TestZotClientListAllRepositoriesReadsEveryCatalogPage(t *testing.T) {
	// Arrange
	client, _ := newTestZotClient(t, map[string][]string{
		testProjectID + "/app": {"v1"},
		testProjectID + "/db":  {"v1"},
		otherProjectID + "/x":  {"v1"},
	})

	// Act
	got, err := client.ListAllRepositories(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListAllRepositories: %v", err)
	}
	want := []string{testProjectID + "/app", testProjectID + "/db", otherProjectID + "/x"}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("repositories = %v, want %v", got, want)
	}
}

func TestZotClientManifestBlobsReturnsConfigAndLayers(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})
	zot.manifests = map[string]string{
		testProjectID + "/app@v1": imageManifest([2]any{digestLayerA, 100}, [2]any{digestLayerB, 200}),
	}

	// Act
	blobs, err := client.ManifestBlobs(context.Background(), testProjectID, "app", "v1")

	// Assert
	if err != nil {
		t.Fatalf("ManifestBlobs: %v", err)
	}
	want := []Blob{{digestConfig, 10}, {digestLayerA, 100}, {digestLayerB, 200}}
	if !reflect.DeepEqual(blobs, want) {
		t.Fatalf("blobs = %v, want %v", blobs, want)
	}
}

func TestZotClientManifestBlobsFollowsAnImageIndexToItsChildren(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})
	zot.manifests = map[string]string{
		testProjectID + "/app@v1":             fmt.Sprintf(`{"manifests":[{"digest":%q,"size":50}]}`, digestChild),
		testProjectID + "/app@" + digestChild: imageManifest([2]any{digestLayerA, 100}),
	}

	// Act
	blobs, err := client.ManifestBlobs(context.Background(), testProjectID, "app", "v1")

	// Assert
	if err != nil {
		t.Fatalf("ManifestBlobs: %v", err)
	}
	want := []Blob{{digestChild, 50}, {digestConfig, 10}, {digestLayerA, 100}}
	if !reflect.DeepEqual(blobs, want) {
		t.Fatalf("blobs = %v, want %v", blobs, want)
	}
}

func TestZotClientManifestBlobsReportsMissingManifestAsNotFound(t *testing.T) {
	// Arrange
	client, _ := newTestZotClient(t, map[string][]string{testProjectID + "/app": {"v1"}})

	// Act
	_, err := client.ManifestBlobs(context.Background(), testProjectID, "app", "v1")

	// Assert
	if !errors.Is(err, ErrRepositoryNotFound) {
		t.Fatalf("err = %v, want ErrRepositoryNotFound", err)
	}
}

func TestZotClientManifestBlobsRejectsABadReference(t *testing.T) {
	// Arrange
	client, zot := newTestZotClient(t, nil)

	// Act
	_, err := client.ManifestBlobs(context.Background(), testProjectID, "app", "../evil")

	// Assert
	if !errors.Is(err, ErrInvalidName) {
		t.Fatalf("err = %v, want ErrInvalidName", err)
	}
	if len(zot.requests) != 0 {
		t.Fatalf("a bad reference reached zot: %v", zot.requests)
	}
}

type fakeUsageSource struct {
	repos    []string
	tags     map[string][]string
	blobs    map[string][]Blob // "<repo>@<tag>"
	listErr  error
	blobsErr error
}

func (f *fakeUsageSource) ListAllRepositories(context.Context) ([]string, error) {
	return f.repos, f.listErr
}

func (f *fakeUsageSource) ListTags(_ context.Context, projectID, repo string) ([]string, error) {
	tags, ok := f.tags[projectID+"/"+repo]
	if !ok {
		return nil, ErrRepositoryNotFound
	}
	return tags, nil
}

func (f *fakeUsageSource) ManifestBlobs(_ context.Context, projectID, repo, ref string) ([]Blob, error) {
	if f.blobsErr != nil {
		return nil, f.blobsErr
	}
	b, ok := f.blobs[projectID+"/"+repo+"@"+ref]
	if !ok {
		return nil, ErrRepositoryNotFound
	}
	return b, nil
}

func TestUsageCollectorCountsRepositoriesTagsAndDeduplicatedBytesPerProject(t *testing.T) {
	// Arrange
	src := &fakeUsageSource{
		repos: []string{testProjectID + "/app", testProjectID + "/worker", otherProjectID + "/x", "not-a-project/y"},
		tags: map[string][]string{
			testProjectID + "/app":    {"v1", "v2"},
			testProjectID + "/worker": {"v1"},
			otherProjectID + "/x":     {"v1"},
		},
		blobs: map[string][]Blob{
			testProjectID + "/app@v1":    {{digestConfig, 10}, {digestLayerA, 100}},
			testProjectID + "/app@v2":    {{digestConfig, 10}, {digestLayerA, 100}, {digestLayerB, 200}},
			testProjectID + "/worker@v1": {{digestLayerA, 100}},
			otherProjectID + "/x@v1":     {{digestLayerA, 100}},
		},
	}

	// Act
	got, err := NewUsageCollector(src, nil).Collect(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	want := map[string]ProjectUsage{
		testProjectID:  {Repositories: 2, Tags: 3, Bytes: 310},
		otherProjectID: {Repositories: 1, Tags: 1, Bytes: 100},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("usage = %v, want %v", got, want)
	}
}

func TestUsageCollectorSkipsRepositoriesAndTagsDeletedMidScan(t *testing.T) {
	// Arrange: "gone" has no tags entry (ListTags -> not found); v2 has no manifest.
	src := &fakeUsageSource{
		repos: []string{testProjectID + "/app", testProjectID + "/gone"},
		tags:  map[string][]string{testProjectID + "/app": {"v1", "v2"}},
		blobs: map[string][]Blob{testProjectID + "/app@v1": {{digestLayerA, 100}}},
	}

	// Act
	got, err := NewUsageCollector(src, nil).Collect(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if want := (ProjectUsage{Repositories: 1, Tags: 1, Bytes: 100}); got[testProjectID] != want {
		t.Fatalf("usage = %v, want %v", got[testProjectID], want)
	}
}

func TestUsageCollectorFailsWhenZotIsUnavailable(t *testing.T) {
	// Arrange
	src := &fakeUsageSource{
		repos:    []string{testProjectID + "/app"},
		tags:     map[string][]string{testProjectID + "/app": {"v1"}},
		blobsErr: ErrZotUnavailable,
	}

	// Act
	_, err := NewUsageCollector(src, nil).Collect(context.Background())

	// Assert
	if !errors.Is(err, ErrZotUnavailable) {
		t.Fatalf("err = %v, want ErrZotUnavailable", err)
	}
}

func observeUsage(t *testing.T, c *UsageCollector) map[string]map[string]int64 {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	if err := c.Register(meter); err != nil {
		t.Fatalf("Register: %v", err)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect: %v", err)
	}
	out := map[string]map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			g, ok := m.Data.(metricdata.Gauge[int64])
			if !ok {
				t.Fatalf("metric %s is %T, want an int64 gauge", m.Name, m.Data)
			}
			out[m.Name] = map[string]int64{}
			for _, dp := range g.DataPoints {
				id, _ := dp.Attributes.Value("project_id")
				out[m.Name][id.AsString()] = dp.Value
			}
		}
	}
	return out
}

func TestUsageCollectorPublishesPerProjectGaugesFromTheLastRefresh(t *testing.T) {
	// Arrange
	src := &fakeUsageSource{
		repos: []string{testProjectID + "/app"},
		tags:  map[string][]string{testProjectID + "/app": {"v1"}},
		blobs: map[string][]Blob{testProjectID + "/app@v1": {{digestLayerA, 100}}},
	}
	c := NewUsageCollector(src, nil)
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	// Act
	got := observeUsage(t, c)

	// Assert
	want := map[string]map[string]int64{
		"registry_project_repositories": {testProjectID: 1},
		"registry_project_tags":         {testProjectID: 1},
		"registry_project_bytes":        {testProjectID: 100},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gauges = %v, want %v", got, want)
	}
}

func TestUsageCollectorKeepsThePreviousSnapshotWhenARefreshFails(t *testing.T) {
	// Arrange
	src := &fakeUsageSource{
		repos: []string{testProjectID + "/app"},
		tags:  map[string][]string{testProjectID + "/app": {"v1"}},
		blobs: map[string][]Blob{testProjectID + "/app@v1": {{digestLayerA, 100}}},
	}
	c := NewUsageCollector(src, nil)
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatalf("first Refresh: %v", err)
	}
	src.listErr = ErrZotUnavailable

	// Act
	err := c.Refresh(context.Background())

	// Assert
	if !errors.Is(err, ErrZotUnavailable) {
		t.Fatalf("err = %v, want ErrZotUnavailable", err)
	}
	if got := observeUsage(t, c)["registry_project_bytes"][testProjectID]; got != 100 {
		t.Fatalf("bytes after a failed refresh = %d, want the previous 100", got)
	}
}

func TestUsageCollectorLatestReportsTheLastScanAndItsTime(t *testing.T) {
	// Arrange
	src := &fakeUsageSource{
		repos: []string{testProjectID + "/app"},
		tags:  map[string][]string{testProjectID + "/app": {"v1"}},
		blobs: map[string][]Blob{testProjectID + "/app@v1": {{digestLayerA, 100}}},
	}
	c := NewUsageCollector(src, nil)
	scanned := time.Date(2026, 10, 22, 10, 3, 0, 0, time.UTC)
	c.now = func() time.Time { return scanned }

	// Act
	_, beforeScan, _ := c.Latest(context.Background())
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	bytes, measuredAt, err := c.Latest(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if !beforeScan.IsZero() {
		t.Fatalf("measuredAt before any scan = %v, want zero", beforeScan)
	}
	if !measuredAt.Equal(scanned) || bytes[testProjectID] != 100 {
		t.Fatalf("Latest = %v at %v, want 100 bytes at %v", bytes, measuredAt, scanned)
	}
}

func TestUsageCollectorLatestKeepsThePreviousMeasurementWhenARefreshFails(t *testing.T) {
	// Arrange
	src := &fakeUsageSource{
		repos: []string{testProjectID + "/app"},
		tags:  map[string][]string{testProjectID + "/app": {"v1"}},
		blobs: map[string][]Blob{testProjectID + "/app@v1": {{digestLayerA, 100}}},
	}
	c := NewUsageCollector(src, nil)
	first := time.Date(2026, 10, 22, 10, 3, 0, 0, time.UTC)
	c.now = func() time.Time { return first }
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatalf("first Refresh: %v", err)
	}
	c.now = func() time.Time { return first.Add(15 * time.Minute) }
	src.listErr = ErrZotUnavailable

	// Act
	_ = c.Refresh(context.Background())
	_, measuredAt, _ := c.Latest(context.Background())

	// Assert: the stale values keep their own time, so Metering can see they are old.
	if !measuredAt.Equal(first) {
		t.Fatalf("measuredAt = %v, want the first scan %v", measuredAt, first)
	}
}
