package observability

import (
	"fmt"

	"go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

// newMeterProviderWithReader wires res into a MeterProvider backed by
// reader. Unlike tracing there is no no-op fallback branch: the Prometheus
// exporter is pull-based (a scrape that never happens simply never reads
// it), so it is always attached (design doc 3章).
func newMeterProviderWithReader(res *resource.Resource, reader sdkmetric.Reader, views ...sdkmetric.View) *sdkmetric.MeterProvider {
	return sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(reader),
		sdkmetric.WithView(views...),
	)
}

// messageSizeViews drop the RPC message-size histograms (Config.DropRPCMessageSizes).
func messageSizeViews() []sdkmetric.View {
	drop := sdkmetric.Stream{Aggregation: sdkmetric.AggregationDrop{}}
	return []sdkmetric.View{
		sdkmetric.NewView(sdkmetric.Instrument{Name: "rpc.*.request.size"}, drop),
		sdkmetric.NewView(sdkmetric.Instrument{Name: "rpc.*.response.size"}, drop),
	}
}

// newMeterProvider builds the MeterProvider Init installs globally, using
// the OTel Prometheus exporter as the pull-based Reader (design doc 3章, 8章).
func newMeterProvider(res *resource.Resource, views ...sdkmetric.View) (*sdkmetric.MeterProvider, error) {
	exporter, err := prometheus.New()
	if err != nil {
		return nil, fmt.Errorf("observability: create Prometheus exporter: %w", err)
	}
	return newMeterProviderWithReader(res, exporter, views...), nil
}
