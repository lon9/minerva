package workloadauth

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const meterName = "github.com/lon9/minerva/services/workloadauth"

// Values of the "outcome" attribute.
const (
	outcomeAllowed         = "allowed"
	outcomeDenied          = "denied"
	outcomeUnauthenticated = "unauthenticated"
	outcomeUnavailable     = "unavailable"
)

// Values of the "cache" attribute: whether the permission cache answered.
// "none" is a request rejected before the permission check.
const (
	cacheHit  = "hit"
	cacheMiss = "miss"
	cacheNone = "none"
)

// Created at package load so the instruments follow the global MeterProvider
// installed later by observability.Start (see pkg/observability/authz_metrics.go).
var (
	requestCounter  = newRequestCounter()
	requestDuration = newRequestDuration()
)

func newRequestCounter() metric.Int64Counter {
	c, err := otel.Meter(meterName).Int64Counter(
		"minerva.workload_auth.requests",
		metric.WithDescription("ForwardAuth requests by outcome and whether the permission cache answered (cache hit ratio = hit / (hit + miss))"),
	)
	if err != nil {
		panic(fmt.Sprintf("workloadauth: create requests counter: %v", err))
	}
	return c
}

func newRequestDuration() metric.Float64Histogram {
	h, err := otel.Meter(meterName).Float64Histogram(
		"minerva.workload_auth.request.duration",
		metric.WithUnit("s"),
		// The SDK default boundaries (0..10000) assume milliseconds; every
		// sample here would fall into the first bucket.
		metric.WithExplicitBucketBoundaries(0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1),
		metric.WithDescription("ForwardAuth handling latency by outcome and cache, including the IAM Authz round trip on a cache miss"),
	)
	if err != nil {
		panic(fmt.Sprintf("workloadauth: create request duration histogram: %v", err))
	}
	return h
}

func recordRequest(ctx context.Context, outcome, cache string, d time.Duration) {
	opt := metric.WithAttributes(attribute.String("outcome", outcome), attribute.String("cache", cache))
	requestCounter.Add(ctx, 1, opt)
	requestDuration.Record(ctx, d.Seconds(), opt)
}
