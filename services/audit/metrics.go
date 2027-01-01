package audit

import (
	"context"
	"time"
)

// Metrics is what the ingest path reports (audit-log-design.md 6章・8章). The
// production implementation is OTel-backed (NewOTelMetrics); tests use a fake.
// source is the sender's source_service.
type Metrics interface {
	// EventsAccepted counts events committed to ClickHouse.
	EventsAccepted(ctx context.Context, source string, n int)
	// EventsRejected counts events refused by validation, labelled by one of the
	// closed reason* values.
	EventsRejected(ctx context.Context, source, reason string, n int)
	// RateLimited counts events in requests refused with RESOURCE_EXHAUSTED by
	// the per-source rate limit.
	RateLimited(ctx context.Context, source string, n int)
	// AuthRejected counts ingest calls refused by the auth interceptor, labelled
	// by one of the authReason* values. A call refused for authentication has no
	// trustworthy source_service, so it carries no source label.
	AuthRejected(ctx context.Context, reason string)
	// RetentionFallback counts retention_class resolutions that fell back to the
	// default because the policy store could not be read (4.2節). One call per
	// resolved project per request, so a sustained outage shows as a steady rate.
	RetentionFallback(ctx context.Context)
	// BatchCommitted records one successful ClickHouse insert.
	BatchCommitted(ctx context.Context, events int, elapsed time.Duration)
	// BatchFailed counts events in a batch abandoned after the retries ran out.
	BatchFailed(ctx context.Context, events int)
}

// nopMetrics discards everything. It is the default when no Metrics is given.
type nopMetrics struct{}

func (nopMetrics) EventsAccepted(context.Context, string, int)         {}
func (nopMetrics) EventsRejected(context.Context, string, string, int) {}
func (nopMetrics) RateLimited(context.Context, string, int)            {}
func (nopMetrics) AuthRejected(context.Context, string)                {}
func (nopMetrics) RetentionFallback(context.Context)                   {}
func (nopMetrics) BatchCommitted(context.Context, int, time.Duration)  {}
func (nopMetrics) BatchFailed(context.Context, int)                    {}
