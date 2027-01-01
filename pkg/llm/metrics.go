package llm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// MeterName is the instrumentation scope of the LLM client metrics.
const MeterName = "github.com/lon9/minerva/pkg/llm"

const (
	outcomeOK       = "ok"
	outcomeCanceled = "canceled"

	operationComplete = "complete"
	operationStream   = "stream"
)

// metricsClient records the duration and token usage of each call to inner.
type metricsClient struct {
	inner    Client
	provider string
	duration metric.Float64Histogram
	tokens   metric.Int64Counter
}

// WithMetrics wraps c so every call is reported on meter: its duration, labelled
// by provider, operation (complete/stream) and outcome (ok, canceled, or the
// llm.ErrorKind), and the tokens it used. The model name is deliberately not a
// label: tenants choose it freely, which would make the cardinality unbounded.
// It panics if an instrument cannot be created, which only happens on a
// programming error.
func WithMetrics(c Client, provider string, meter metric.Meter) Client {
	duration, err := meter.Float64Histogram("minerva.ai.llm.request.duration",
		metric.WithDescription("Duration of LLM provider calls, by provider, operation and outcome"),
		metric.WithUnit("s"))
	if err != nil {
		panic(fmt.Sprintf("llm: create duration histogram: %v", err))
	}
	tokens, err := meter.Int64Counter("minerva.ai.llm.tokens",
		metric.WithDescription("Tokens used by successful LLM calls, by provider and type (input/output)"))
	if err != nil {
		panic(fmt.Sprintf("llm: create tokens counter: %v", err))
	}
	return &metricsClient{inner: c, provider: provider, duration: duration, tokens: tokens}
}

func (m *metricsClient) Complete(ctx context.Context, req Request) (*Response, error) {
	start := time.Now()
	resp, err := m.inner.Complete(ctx, req)
	m.record(ctx, operationComplete, start, resp, err)
	return resp, err
}

func (m *metricsClient) Stream(ctx context.Context, req Request, onText func(string) error) (*Response, error) {
	start := time.Now()
	resp, err := m.inner.Stream(ctx, req, onText)
	m.record(ctx, operationStream, start, resp, err)
	return resp, err
}

func (m *metricsClient) record(ctx context.Context, operation string, start time.Time, resp *Response, err error) {
	// The caller's context may already be canceled; reporting must still happen.
	ctx = context.WithoutCancel(ctx)
	provider := attribute.String("provider", m.provider)
	m.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		provider,
		attribute.String("operation", operation),
		attribute.String("outcome", outcomeOf(err))))
	if err != nil || resp == nil {
		return
	}
	m.tokens.Add(ctx, int64(resp.Usage.InputTokens), metric.WithAttributes(provider, attribute.String("type", "input")))
	m.tokens.Add(ctx, int64(resp.Usage.OutputTokens), metric.WithAttributes(provider, attribute.String("type", "output")))
}

func outcomeOf(err error) string {
	switch {
	case err == nil:
		return outcomeOK
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return outcomeCanceled
	default:
		return string(KindOf(err))
	}
}
