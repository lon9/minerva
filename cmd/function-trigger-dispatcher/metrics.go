package main

import (
	"net/http"
	"time"

	"github.com/lon9/minerva/pkg/observability"
)

// metricsReadHeaderTimeout bounds how long a slow client can hold the metrics listener open.
const metricsReadHeaderTimeout = 10 * time.Second

// newMetricsServer serves /metrics and nothing else.
func newMetricsServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           observability.NewMetricsMux(false),
		ReadHeaderTimeout: metricsReadHeaderTimeout,
	}
}
