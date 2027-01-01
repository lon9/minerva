package main

import (
	"net/http"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/observability"
)

// newHTTPMux builds the mux httpServer serves: servicePath's Connect
// handler (already instrumented via otelconnect, design doc 4章 Phase 1 -
// no separate otelhttp wrap needed here, unlike iam-authz/iam-admin's plain
// net/http handlers) plus a /metrics scrape endpoint (design doc 15章 Phase
// 3). Split out so tests can assert routing without project-admin's full
// dependency wiring.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newServiceOperatorMux builds the internal-only listener's mux: the
// ServiceOperatorService (ADR-0029) and ProjectPlatformAdminService
// (ADR-0057) Connect handlers and nothing else - no /metrics, no tenant
// ProjectService. Both are guarded by platform status claims alone
// (trusted_system_service for ServiceOperatorService, is_operator for
// ProjectPlatformAdminService) and must stay off the public listener
// newHTTPMux serves. Mirrors cmd/audit-admin's newPlatformHTTPMux, which
// joins AuditPlatformAdminService and ServiceOperatorService the same way.
func newServiceOperatorMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
