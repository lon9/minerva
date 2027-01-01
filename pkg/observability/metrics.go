package observability

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// MetricsHandler returns the Prometheus scrape endpoint handler for the
// metrics newMeterProvider's Prometheus exporter registers into
// prometheus.DefaultRegisterer (design doc 8章) - each cmd/*/main.go mounts
// this at "/metrics" (design doc 15章 Phase 3) instead of importing promhttp
// directly, mirroring BuildInfoVersion's "one shared func per concern"
// shape.
func MetricsHandler() http.Handler {
	return promhttp.Handler()
}
