package main

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func buildWithLogsCondition(name string, status metav1.ConditionStatus) *paasv1beta1.Build {
	b := &paasv1beta1.Build{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "env-a"}}
	if status != "" {
		b.Status.Conditions = []metav1.Condition{{
			Type: paasv1beta1.ConditionBuildLogsArchived, Status: status, Reason: "x",
		}}
	}
	return b
}

func TestLogArchiveFailingGauge_CountsOnlyBuildsWhoseArchiveFailed(t *testing.T) {
	// Arrange
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		buildWithLogsCondition("failing-1", metav1.ConditionFalse),
		buildWithLogsCondition("failing-2", metav1.ConditionFalse),
		buildWithLogsCondition("archived", metav1.ConditionTrue),
		buildWithLogsCondition("no-condition", ""),
	).Build()
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	require.NoError(t, registerLogArchiveFailing(meter, c, slog.Default()))

	// Act
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	// Assert
	var got []int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "paas_build_log_archive_failing" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Gauge[int64]).DataPoints {
				got = append(got, dp.Value)
			}
		}
	}
	require.Equal(t, []int64{2}, got)
}
