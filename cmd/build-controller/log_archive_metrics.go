package main

import (
	"context"
	"fmt"
	"log/slog"

	"go.opentelemetry.io/otel/metric"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// registerLogArchiveFailing exposes paas_build_log_archive_failing, the number of Builds whose
// log could not be copied to the log bucket (LogsArchived=False). While it is above zero a
// finished Build's log is lost once its Pod is gone, so rules/platform-health-alerts.yml warns
// on it (OPS-11, PXV-03). It is a gauge over the cached Builds, so it falls back to 0 on its own
// when the archive succeeds on a retry. A failed List omits the sample rather than reporting 0.
func registerLogArchiveFailing(meter metric.Meter, reader client.Reader, logger *slog.Logger) error {
	_, err := meter.Int64ObservableGauge("paas_build_log_archive_failing",
		metric.WithDescription("Builds whose log could not be archived to the log bucket"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			n, err := countLogArchiveFailing(ctx, reader)
			if err != nil {
				logger.WarnContext(ctx, "count builds with failing log archive; sample omitted", "error", err)
				return nil
			}
			o.Observe(n)
			return nil
		}))
	if err != nil {
		return fmt.Errorf("register log archive gauge: %w", err)
	}
	return nil
}

func countLogArchiveFailing(ctx context.Context, reader client.Reader) (int64, error) {
	var builds paasv1beta1.BuildList
	if err := reader.List(ctx, &builds); err != nil {
		return 0, err
	}
	var n int64
	for i := range builds.Items {
		if apimeta.IsStatusConditionPresentAndEqual(builds.Items[i].Status.Conditions,
			paasv1beta1.ConditionBuildLogsArchived, metav1.ConditionFalse) {
			n++
		}
	}
	return n, nil
}
