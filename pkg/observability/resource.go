package observability

import (
	"context"
	"os"

	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

// newResource builds the Resource shared by the TracerProvider and
// MeterProvider (design doc 3章): service.name/service.version straight from
// cfg, service.namespace fixed to "minerva", and service.instance.id from
// os.Hostname() (the Pod name on K8s).
func newResource(ctx context.Context, cfg Config) (*resource.Resource, error) {
	instanceID, err := os.Hostname()
	if err != nil {
		instanceID = "unknown"
	}

	return resource.New(ctx,
		resource.WithSchemaURL(semconv.SchemaURL),
		resource.WithAttributes(
			semconv.ServiceName(cfg.ServiceName),
			semconv.ServiceVersion(cfg.ServiceVersion),
			semconv.ServiceNamespace("minerva"),
			semconv.ServiceInstanceID(instanceID),
		),
	)
}
