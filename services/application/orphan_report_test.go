package application_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"google.golang.org/grpc"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/application"
)

// fakeMissingFinder answers FindMissingResources from fixed sets and records
// every call so batching can be asserted.
type fakeMissingFinder struct {
	missingProjects map[string]bool
	missingEnvs     map[string]bool
	calls           [][2]int // [len(projectIDs), len(environmentIDs)] per call
	err             error
}

func (f *fakeMissingFinder) FindMissingResources(_ context.Context, projectIDs, environmentIDs []string) ([]string, []string, error) {
	f.calls = append(f.calls, [2]int{len(projectIDs), len(environmentIDs)})
	if f.err != nil {
		return nil, nil, f.err
	}
	var mp, me []string
	for _, id := range projectIDs {
		if f.missingProjects[id] {
			mp = append(mp, id)
		}
	}
	for _, id := range environmentIDs {
		if f.missingEnvs[id] {
			me = append(me, id)
		}
	}
	return mp, me, nil
}

func labelled(name, ns, projectID, envID string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{
		paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: envID,
	}}
}

func TestOrphanReporter_CountsResourcesWhoseProjectOrEnvironmentIsMissing(t *testing.T) {
	// Arrange
	kube := newClient(t,
		&paasv1beta1.Environment{Name: "env-live", Spec: paasv1beta1.EnvironmentSpec{ProjectID: "p-live", EnvironmentID: "e-live"}},
		&paasv1beta1.Environment{Name: "env-gone", Spec: paasv1beta1.EnvironmentSpec{ProjectID: "p-gone", EnvironmentID: "e-gone"}},
		&paasv1beta1.Application{ObjectMeta: labelled("a-live", "env-e-live", "p-live", "e-live")},
		&paasv1beta1.Application{ObjectMeta: labelled("a-gone-env", "env-e-gone", "p-live", "e-gone")},
		&paasv1beta1.Application{ObjectMeta: labelled("a-gone-proj", "env-e-live", "p-gone", "e-live")},
		&paasv1beta1.Build{ObjectMeta: labelled("b-gone", "env-e-gone", "p-gone", "e-gone")},
		&paasv1beta1.Release{ObjectMeta: labelled("r-live", "env-e-live", "p-live", "e-live")},
		&paasv1beta1.Release{Name: "r-unlabelled", Namespace: "env-e-live"},
		&paasv1beta1.ConfigRevision{ObjectMeta: labelled("c-live", "env-e-live", "p-live", "e-live")},
		&paasv1beta1.ConfigRevision{ObjectMeta: labelled("c-gone", "env-e-gone", "p-live", "e-gone")},
		&paasv1beta1.Job{ObjectMeta: labelled("j-gone", "env-e-live", "p-gone", "e-live")},
	)
	finder := &fakeMissingFinder{missingProjects: map[string]bool{"p-gone": true}, missingEnvs: map[string]bool{"e-gone": true}}
	reporter := application.NewOrphanReporter(kube, finder)

	// Act
	counts, err := reporter.Report(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, application.OrphanCounts{
		"Environment":    1,
		"Application":    2,
		"Build":          1,
		"Release":        0,
		"ConfigRevision": 1,
		"Job":            1,
		"Database":       0, "Function": 0, "KVStore": 0, "Volume": 0, "Workspace": 0, "CustomDomain": 0,
	}, counts)
}

func TestOrphanReporter_DeduplicatesIDsAndSplitsBatches(t *testing.T) {
	// Arrange: 1200 environments with distinct ids, plus many Applications reusing them.
	var objs []client.Object
	for i := range 1200 {
		objs = append(objs, &paasv1beta1.Environment{
			Name: fmt.Sprintf("env-%d", i),
			Spec: paasv1beta1.EnvironmentSpec{ProjectID: "p-1", EnvironmentID: fmt.Sprintf("e-%d", i)},
		})
	}
	finder := &fakeMissingFinder{}
	reporter := application.NewOrphanReporter(newClient(t, objs...), finder)

	// Act
	_, err := reporter.Report(context.Background())

	// Assert: 1 distinct project, 1200 distinct environments, 500 per call.
	require.NoError(t, err)
	total := [2]int{}
	for _, c := range finder.calls {
		require.LessOrEqual(t, c[0], application.OrphanBatchSize)
		require.LessOrEqual(t, c[1], application.OrphanBatchSize)
		total[0] += c[0]
		total[1] += c[1]
	}
	require.Equal(t, [2]int{1, 1200}, total)
	require.Len(t, finder.calls, 3)
}

func TestOrphanReporter_ReturnsErrorWhenProjectServiceFails(t *testing.T) {
	// Arrange
	kube := newClient(t, &paasv1beta1.Environment{Name: "env-x", Spec: paasv1beta1.EnvironmentSpec{ProjectID: "p", EnvironmentID: "e"}})
	reporter := application.NewOrphanReporter(kube, &fakeMissingFinder{err: errors.New("unavailable")})

	// Act
	_, err := reporter.Report(context.Background())

	// Assert: a failed check must not be reported as "zero orphans".
	require.Error(t, err)
}

func TestOrphanReporter_SkipsProjectServiceWhenThereAreNoResources(t *testing.T) {
	// Arrange
	finder := &fakeMissingFinder{}
	reporter := application.NewOrphanReporter(newClient(t), finder)

	// Act
	counts, err := reporter.Report(context.Background())

	// Assert
	require.NoError(t, err)
	require.Empty(t, finder.calls)
	require.Equal(t, application.OrphanCounts{"Environment": 0, "Application": 0, "Build": 0, "Release": 0, "ConfigRevision": 0, "Job": 0, "Database": 0, "Function": 0, "KVStore": 0, "Volume": 0, "Workspace": 0, "CustomDomain": 0}, counts)
}

func TestOrphanGauge_ExportsLatestCountsPerKind(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	gauge, err := application.NewOrphanGauge(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	require.NoError(t, err)
	gauge.Set(application.OrphanCounts{"Application": 2, "Build": 0})

	// Act
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	// Assert
	got := map[string]int64{}
	for _, m := range rm.ScopeMetrics[0].Metrics {
		require.Equal(t, "paas_orphan_resources", m.Name)
		for _, dp := range m.Data.(metricdata.Gauge[int64]).DataPoints {
			kind, _ := dp.Attributes.Value("kind")
			got[kind.AsString()] = dp.Value
		}
	}
	require.Equal(t, map[string]int64{"Application": 2, "Build": 0}, got)
}

func TestRunOrphanReport_KeepsPreviousValueWhenAReportFails(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	gauge, err := application.NewOrphanGauge(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	require.NoError(t, err)
	gauge.Set(application.OrphanCounts{"Application": 3})
	kube := newClient(t, &paasv1beta1.Environment{Name: "env-x", Spec: paasv1beta1.EnvironmentSpec{ProjectID: "p", EnvironmentID: "e"}})
	reporter := application.NewOrphanReporter(kube, &fakeMissingFinder{err: errors.New("unavailable")})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the first run still executes once, then the loop exits

	// Act
	application.RunOrphanReport(ctx, reporter, gauge, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Assert
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	dp := rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.Gauge[int64]).DataPoints[0]
	require.Equal(t, int64(3), dp.Value)
}

type fakePlatformClient struct {
	req  *projectv1.FindMissingResourcesRequest
	resp *projectv1.FindMissingResourcesResponse
}

func (f *fakePlatformClient) FindMissingResources(_ context.Context, in *projectv1.FindMissingResourcesRequest, _ ...grpc.CallOption) (*projectv1.FindMissingResourcesResponse, error) {
	f.req = in
	return f.resp, nil
}

func TestProjectMissingFinder_MapsRequestAndResponse(t *testing.T) {
	// Arrange
	fake := &fakePlatformClient{resp: &projectv1.FindMissingResourcesResponse{MissingProjectIds: []string{"p2"}, MissingEnvironmentIds: []string{"e2"}}}

	// Act
	mp, me, err := application.NewProjectMissingFinder(fake).FindMissingResources(context.Background(), []string{"p1", "p2"}, []string{"e2"})

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"p1", "p2"}, fake.req.GetProjectIds())
	require.Equal(t, []string{"e2"}, fake.req.GetEnvironmentIds())
	require.Equal(t, []string{"p2"}, mp)
	require.Equal(t, []string{"e2"}, me)
}

// fakeClusters serves a fixed client per cluster ID, as kubeclient.Registry does.
type fakeClusters map[string]client.Client

func (f fakeClusters) Client(id string) (client.Client, error) {
	c, ok := f[id]
	if !ok {
		return nil, fmt.Errorf("unknown cluster %q", id)
	}
	return c, nil
}

func (f fakeClusters) ClusterIDs() []string {
	ids := make([]string, 0, len(f))
	for id := range f {
		ids = append(ids, id)
	}
	return ids
}

func TestOrphanReporter_CountsAcrossEveryWorkloadCluster(t *testing.T) {
	// Arrange: each cluster holds one orphan of a different kind.
	clusters := fakeClusters{
		"a": newClient(t, &paasv1beta1.Application{ObjectMeta: labelled("a-gone", "env-e-gone", "p-live", "e-gone")}),
		"b": newClient(t,
			&paasv1beta1.Build{ObjectMeta: labelled("b-gone", "env-e-gone", "p-live", "e-gone")},
			&paasv1beta1.Release{ObjectMeta: labelled("r-live", "env-e-live", "p-live", "e-live")},
		),
	}
	finder := &fakeMissingFinder{missingEnvs: map[string]bool{"e-gone": true}}
	reporter := application.NewOrphanReporter(kubeclient.NewRouted(clusters), finder,
		application.WithOrphanClusters(kubeclient.StaticClusters("a", "b")))

	// Act
	counts, err := reporter.Report(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, application.OrphanCounts{"Environment": 0, "Application": 1, "Build": 1, "Release": 0, "ConfigRevision": 0, "Job": 0, "Database": 0, "Function": 0, "KVStore": 0, "Volume": 0, "Workspace": 0, "CustomDomain": 0}, counts)
}

func TestOrphanReporter_FailsWhenAnyWorkloadClusterCannotBeListed(t *testing.T) {
	// Arrange: cluster b is not served, so listing it errors.
	clusters := fakeClusters{"a": newClient(t)}
	reporter := application.NewOrphanReporter(kubeclient.NewRouted(clusters), &fakeMissingFinder{},
		application.WithOrphanClusters(kubeclient.StaticClusters("a", "b")))

	// Act
	counts, err := reporter.Report(context.Background())

	// Assert: a partial count must never be published as the answer.
	require.Error(t, err)
	require.Nil(t, counts)
}

func TestOrphanReporter_FindReturnsEachOrphanWithItsLocationAndWhatIsMissing(t *testing.T) {
	// Arrange: orphans in two clusters, one missing its Project, one its
	// Environment, one both. The live Release must not appear.
	created := metav1.NewTime(time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC))
	withCreated := func(m metav1.ObjectMeta) metav1.ObjectMeta { m.CreationTimestamp = created; return m }
	clusters := fakeClusters{
		"a": newClient(t,
			&paasv1beta1.Application{ObjectMeta: withCreated(labelled("app-b", "env-e-live", "p-gone", "e-live"))},
			&paasv1beta1.Application{ObjectMeta: withCreated(labelled("app-a", "env-e-gone", "p-live", "e-gone"))},
		),
		"b": newClient(t,
			&paasv1beta1.Build{ObjectMeta: labelled("build-1", "env-e-gone", "p-gone", "e-gone")},
			&paasv1beta1.Release{ObjectMeta: labelled("rel-live", "env-e-live", "p-live", "e-live")},
		),
	}
	finder := &fakeMissingFinder{missingProjects: map[string]bool{"p-gone": true}, missingEnvs: map[string]bool{"e-gone": true}}
	reporter := application.NewOrphanReporter(kubeclient.NewRouted(clusters), finder, application.WithOrphanClusters(kubeclient.StaticClusters("a", "b")))

	// Act
	report, err := reporter.Find(context.Background())

	// Assert: ordered by kind, then cluster, namespace, name. Times compare with
	// Equal (the fake client's JSON round trip changes the Location pointer).
	require.NoError(t, err)
	require.Len(t, report.Resources, 3)
	require.True(t, created.Time.Equal(report.Resources[0].CreatedAt))
	require.True(t, created.Time.Equal(report.Resources[1].CreatedAt))
	require.True(t, report.Resources[2].CreatedAt.IsZero())
	for i := range report.Resources {
		report.Resources[i].CreatedAt = time.Time{}
	}
	require.Equal(t, []application.OrphanedResource{
		{Kind: "Application", Name: "app-a", Namespace: "env-e-gone", ClusterID: "a", ProjectID: "p-live", EnvironmentID: "e-gone", EnvironmentMissing: true},
		{Kind: "Application", Name: "app-b", Namespace: "env-e-live", ClusterID: "a", ProjectID: "p-gone", EnvironmentID: "e-live", ProjectMissing: true},
		{Kind: "Build", Name: "build-1", Namespace: "env-e-gone", ClusterID: "b", ProjectID: "p-gone", EnvironmentID: "e-gone", ProjectMissing: true, EnvironmentMissing: true},
	}, report.Resources)
	require.Equal(t, application.OrphanCounts{"Environment": 0, "Application": 2, "Build": 1, "Release": 0, "ConfigRevision": 0, "Job": 0, "Database": 0, "Function": 0, "KVStore": 0, "Volume": 0, "Workspace": 0, "CustomDomain": 0}, report.Counts)
}

func TestOrphanReporter_FindReportsAnOrphanedEnvironmentWithoutANamespace(t *testing.T) {
	// Arrange: Environment is cluster-scoped, so it has no namespace.
	kube := newClient(t, &paasv1beta1.Environment{Name: "env-gone", Spec: paasv1beta1.EnvironmentSpec{ProjectID: "p-live", EnvironmentID: "e-gone"}})
	reporter := application.NewOrphanReporter(kube, &fakeMissingFinder{missingEnvs: map[string]bool{"e-gone": true}})

	// Act
	report, err := reporter.Find(context.Background())

	// Assert: single-cluster mode has no cluster id.
	require.NoError(t, err)
	require.Equal(t, []application.OrphanedResource{
		{Kind: "Environment", Name: "env-gone", ProjectID: "p-live", EnvironmentID: "e-gone", EnvironmentMissing: true},
	}, report.Resources)
}

func TestOrphanReporter_FindReturnsEmptyResourcesButEveryKindCountWhenNothingIsOrphaned(t *testing.T) {
	// Act
	report, err := application.NewOrphanReporter(newClient(t), &fakeMissingFinder{}).Find(context.Background())

	// Assert
	require.NoError(t, err)
	require.Empty(t, report.Resources)
	require.Len(t, report.Counts, 12)
}

func TestOrphanReporter_FindReturnsTheReachableClustersAndNamesTheOnesItCouldNotList(t *testing.T) {
	// Arrange: cluster b is not served; a holds an orphan.
	clusters := fakeClusters{
		"a": newClient(t, &paasv1beta1.Application{ObjectMeta: labelled("a-gone", "env-e-gone", "p-live", "e-gone")}),
	}
	finder := &fakeMissingFinder{missingEnvs: map[string]bool{"e-gone": true}}
	reporter := application.NewOrphanReporter(kubeclient.NewRouted(clusters), finder,
		application.WithOrphanClusters(kubeclient.StaticClusters("a", "b")))

	// Act
	report, err := reporter.Find(context.Background())

	// Assert: a's orphan is reported and b is named, so the list is never
	// mistaken for a complete one.
	require.NoError(t, err)
	require.Equal(t, 1, report.Counts["Application"])
	require.Equal(t, []string{"b"}, report.UnreachableClusters)
}

func TestOrphanReporter_FindFailsWhenNoWorkloadClusterCanBeListed(t *testing.T) {
	// Arrange
	reporter := application.NewOrphanReporter(kubeclient.NewRouted(fakeClusters{}), &fakeMissingFinder{},
		application.WithOrphanClusters(kubeclient.StaticClusters("a", "b")))

	// Act
	_, err := reporter.Find(context.Background())

	// Assert: nothing was checked, so an empty list would read as "no orphans".
	require.Error(t, err)
}

// REL-012: the stores added after the first report are compared too.
func TestOrphanReporter_ReportsStatefulAndRoutingResourcesOfAMissingOwner(t *testing.T) {
	// Arrange: of each kind, one resource whose owner is gone.
	kube := newClient(t,
		&paasv1beta1.Database{ObjectMeta: labelled("db-gone", "env-e-gone", "p-live", "e-gone")},
		&paasv1beta1.Function{ObjectMeta: labelled("fn-gone", "env-e-gone", "p-live", "e-gone")},
		&paasv1beta1.KVStore{ObjectMeta: labelled("kv-gone", "env-e-gone", "p-live", "e-gone")},
		&paasv1beta1.Volume{ObjectMeta: labelled("vol-gone", "env-e-gone", "p-live", "e-gone")},
		&paasv1beta1.Workspace{ObjectMeta: labelled("ws-gone", "env-e-gone", "p-live", "e-gone")},
		// A CustomDomain names its Environment only by its Namespace.
		&paasv1beta1.CustomDomain{Name: "dom-gone", Namespace: paasv1beta1.NamespaceName("e-gone"), Spec: paasv1beta1.CustomDomainSpec{ProjectID: "p-live"}},
		&paasv1beta1.CustomDomain{Name: "dom-live", Namespace: paasv1beta1.NamespaceName("e-live"), Spec: paasv1beta1.CustomDomainSpec{ProjectID: "p-live"}},
	)
	finder := &fakeMissingFinder{missingProjects: map[string]bool{"p-gone": true}, missingEnvs: map[string]bool{"e-gone": true}}
	reporter := application.NewOrphanReporter(kube, finder)

	// Act
	report, err := reporter.Find(context.Background())

	// Assert
	require.NoError(t, err)
	var names []string
	for _, r := range report.Resources {
		names = append(names, r.Name)
	}
	require.ElementsMatch(t, []string{"db-gone", "fn-gone", "kv-gone", "vol-gone", "ws-gone", "dom-gone"}, names)
}
