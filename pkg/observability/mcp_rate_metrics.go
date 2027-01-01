package observability

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Values of minerva.authz.mcp_rate_limit.calls' "outcome" attribute (ADR-0162).
// "error" is a call let through because it could not be counted.
const (
	MCPRateLimitAllowed = "allowed"
	MCPRateLimitLimited = "limited"
	MCPRateLimitError   = "error"
)

// mcpRateLimitCalls is created at package load for the same reason as
// authzCheckDuration (see its comment).
var mcpRateLimitCalls = newMCPRateLimitCounter()

func newMCPRateLimitCounter() metric.Int64Counter {
	c, err := otel.Meter(authzMeterName).Int64Counter(
		"minerva.authz.mcp_rate_limit.calls",
		metric.WithDescription("MCP client calls checked against the rate limit, by outcome"),
	)
	if err != nil {
		panic(fmt.Sprintf("observability: create minerva.authz.mcp_rate_limit.calls counter: %v", err))
	}
	return c
}

// RecordMCPRateLimit counts one rate-limit decision.
func RecordMCPRateLimit(ctx context.Context, outcome string) {
	mcpRateLimitCalls.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome)))
}
