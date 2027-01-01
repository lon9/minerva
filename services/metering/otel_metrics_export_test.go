package metering

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/lon9/minerva/db/meteringrepo"
)

// The alert rules (deploy/helm/prometheus/rules/metering-alerts.yml) are written against the
// names the Prometheus exporter derives from the OTel instruments, so a renamed instrument or a
// changed unit must fail here instead of silently emptying the alerts.
func TestRegisterCollectionGauges_exportsTheSeriesNamesTheAlertRulesRead(t *testing.T) {
	// Arrange
	registry := prometheus.NewRegistry()
	exporter, err := otelprom.New(otelprom.WithRegisterer(registry))
	require.NoError(t, err)
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter))
	t.Cleanup(func() { _ = provider.Shutdown(t.Context()) })
	now := time.Date(2026, 10, 23, 10, 30, 0, 0, time.UTC)
	runs := &fakeRunLister{runs: []meteringrepo.CollectorRun{
		{Source: "build", PeriodStart: time.Date(2026, 10, 23, 7, 0, 0, 0, time.UTC), Status: meteringrepo.RunOK},
	}}
	require.NoError(t, RegisterCollectionGauges(provider.Meter("test"), runs, func() time.Time { return now }))

	// Act
	families, err := registry.Gather()
	require.NoError(t, err)

	// Assert
	names := map[string]bool{}
	for _, family := range families {
		names[family.GetName()] = true
	}
	for _, want := range []string{
		"minerva_metering_collection_lag_seconds",
		"minerva_metering_collection_failed_periods",
		"minerva_metering_collection_gap_periods",
	} {
		require.True(t, names[want], "missing %s in %v", want, names)
	}
}
