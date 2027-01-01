package build_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/services/build"
)

type fakeClusters struct {
	clients map[string]client.Client
	errs    map[string]error
}

func (f fakeClusters) ClusterIDs() []string {
	ids := make([]string, 0, len(f.clients)+len(f.errs))
	for id := range f.clients {
		ids = append(ids, id)
	}
	for id := range f.errs {
		ids = append(ids, id)
	}
	return ids
}

func (f fakeClusters) Client(id string) (client.Client, error) {
	if err := f.errs[id]; err != nil {
		return nil, err
	}
	return f.clients[id], nil
}

func usageBuild(name, project string, phase paasv1beta1.BuildPhase, start, completion *time.Time) *paasv1beta1.Build {
	b := &paasv1beta1.Build{
		Name: name, Namespace: "env-e1", Labels: map[string]string{paasv1beta1.LabelProjectID: project}}
	b.Status.Phase = phase
	if start != nil {
		ts := metav1.NewTime(*start)
		b.Status.StartTime = &ts
	}
	if completion != nil {
		ts := metav1.NewTime(*completion)
		b.Status.CompletionTime = &ts
	}
	return b
}

func usageClient(t *testing.T, builds ...*paasv1beta1.Build) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	objs := make([]client.Object, len(builds))
	for i, b := range builds {
		objs[i] = b
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

var hour = time.Date(2026, 10, 22, 10, 0, 0, 0, time.UTC)

func intervalOf(t *testing.T, src *build.UsageSource) map[string]float64 {
	t.Helper()
	resp, err := src.Interval(context.Background(), []string{"build"}, hour, hour.Add(time.Hour), 0, "")
	require.NoError(t, err)
	got := map[string]float64{}
	for _, v := range resp.GetValues() {
		require.Equal(t, "build", v.GetMeter())
		require.Equal(t, "build", v.GetService())
		require.Equal(t, "seconds", v.GetUnit())
		got[v.GetProjectId()] += v.GetQuantity()
	}
	return got
}

func TestUsageSource_declaresTheBuildIntervalMeter(t *testing.T) {
	// Arrange
	src := build.NewUsageSource(fakeClusters{}, time.Now)

	// Act
	meters := src.SupportedMeters()

	// Assert
	require.Len(t, meters, 1)
	require.Equal(t, "build", meters[0].GetMeter())
	require.Equal(t, meteringv1.MeterKind_METER_KIND_INTERVAL, meters[0].GetKind())
}

func TestUsageSource_Interval_countsOnlyTheSecondsInsideThePeriod(t *testing.T) {
	cases := []struct {
		name  string
		build *paasv1beta1.Build
		want  float64
	}{
		{"fully inside", usageBuild("b", "p1", paasv1beta1.BuildPhaseSucceeded, new(hour.Add(10*time.Minute)), new(hour.Add(12*time.Minute))), 120},
		{"started before the period", usageBuild("b", "p1", paasv1beta1.BuildPhaseSucceeded, new(hour.Add(-5*time.Minute)), new(hour.Add(5*time.Minute))), 300},
		{"finishes after the period", usageBuild("b", "p1", paasv1beta1.BuildPhaseFailed, new(hour.Add(50*time.Minute)), new(hour.Add(70*time.Minute))), 600},
		{"spans the whole period", usageBuild("b", "p1", paasv1beta1.BuildPhaseSucceeded, new(hour.Add(-time.Hour)), new(hour.Add(2*time.Hour))), 3600},
		{"running is cut at the period end", usageBuild("b", "p1", paasv1beta1.BuildPhaseRunning, new(hour.Add(45*time.Minute)), nil), 900},
		{"ended before the period", usageBuild("b", "p1", paasv1beta1.BuildPhaseSucceeded, new(hour.Add(-2*time.Hour)), new(hour.Add(-time.Hour))), 0},
		{"starts after the period", usageBuild("b", "p1", paasv1beta1.BuildPhaseRunning, new(hour.Add(2*time.Hour)), nil), 0},
		{"never started", usageBuild("b", "p1", paasv1beta1.BuildPhasePending, nil, nil), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			src := build.NewUsageSource(fakeClusters{clients: map[string]client.Client{"c1": usageClient(t, tc.build)}},
				func() time.Time { return hour.Add(24 * time.Hour) })

			// Act
			got := intervalOf(t, src)

			// Assert
			require.InDelta(t, tc.want, got["p1"], 0.001)
			if tc.want == 0 {
				require.NotContains(t, got, "p1", "a project with no usage gets no row")
			}
		})
	}
}

func TestUsageSource_Interval_sumsPerProjectAcrossBuildsAndClusters(t *testing.T) {
	// Arrange
	c1 := usageClient(t,
		usageBuild("a", "p1", paasv1beta1.BuildPhaseSucceeded, new(hour), new(hour.Add(time.Minute))),
		usageBuild("b", "p1", paasv1beta1.BuildPhaseSucceeded, new(hour), new(hour.Add(2*time.Minute))),
		usageBuild("c", "p2", paasv1beta1.BuildPhaseSucceeded, new(hour), new(hour.Add(10*time.Second))))
	c2 := usageClient(t, usageBuild("d", "p1", paasv1beta1.BuildPhaseSucceeded, new(hour), new(hour.Add(30*time.Second))))
	src := build.NewUsageSource(fakeClusters{clients: map[string]client.Client{"c1": c1, "c2": c2}},
		func() time.Time { return hour.Add(24 * time.Hour) })

	// Act
	got := intervalOf(t, src)

	// Assert
	require.InDelta(t, 60+120+30, got["p1"], 0.001)
	require.InDelta(t, 10, got["p2"], 0.001)
}

func TestUsageSource_Interval_isRepeatable(t *testing.T) {
	// Arrange: a Build that is still running when asked, for a closed period.
	now := hour.Add(3 * time.Hour)
	src := build.NewUsageSource(fakeClusters{clients: map[string]client.Client{
		"c1": usageClient(t, usageBuild("a", "p1", paasv1beta1.BuildPhaseRunning, new(hour.Add(30*time.Minute)), nil)),
	}}, func() time.Time { return now })

	// Act
	first := intervalOf(t, src)
	now = now.Add(2 * time.Hour)
	second := intervalOf(t, src)

	// Assert
	require.Equal(t, first, second)
	require.InDelta(t, 1800, first["p1"], 0.001)
}

func TestUsageSource_Interval_doesNotCountTheFutureOfARunningBuild(t *testing.T) {
	// Arrange: the period has not ended yet.
	now := hour.Add(30 * time.Minute)
	src := build.NewUsageSource(fakeClusters{clients: map[string]client.Client{
		"c1": usageClient(t, usageBuild("a", "p1", paasv1beta1.BuildPhaseRunning, new(hour.Add(10*time.Minute)), nil)),
	}}, func() time.Time { return now })

	// Act
	got := intervalOf(t, src)

	// Assert
	require.InDelta(t, 1200, got["p1"], 0.001)
}

func TestUsageSource_Interval_reportsAnUnreachableClusterAsPartialFailure(t *testing.T) {
	// Arrange
	src := build.NewUsageSource(fakeClusters{
		clients: map[string]client.Client{"ok": usageClient(t, usageBuild("a", "p1", paasv1beta1.BuildPhaseSucceeded, new(hour), new(hour.Add(time.Minute))))},
		errs:    map[string]error{"down": errors.New("dial: connection refused")},
	}, func() time.Time { return hour.Add(24 * time.Hour) })

	// Act
	resp, err := src.Interval(context.Background(), []string{"build"}, hour, hour.Add(time.Hour), 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetValues(), 1)
	require.Len(t, resp.GetPartialFailures(), 1)
	require.Equal(t, "down", resp.GetPartialFailures()[0].GetClusterId())
}
