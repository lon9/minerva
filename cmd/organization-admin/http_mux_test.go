package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"
)

// TestNewHTTPMux_DoesNotServeOrganizationPlatformAdminService proves the
// *public* mux (newHTTPMux, behind the Traefik public entrypoint) never
// routes OrganizationPlatformAdminService: that service is trusted-system-
// service-only (Phase 3) and must stay off the public listener, served
// instead by newPlatformHTTPMux on cfg.PlatformHTTPAddr
// (docs/todo/organization-service-implementation-todo.md Phase 3's remaining
// checkbox: proving the two are separate listeners).
func TestNewHTTPMux_DoesNotServeOrganizationPlatformAdminService(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.organization.v1.OrganizationService/GetOrganization"))

	// Act
	req := httptest.NewRequest(http.MethodGet, "/paas.organization.v1.OrganizationPlatformAdminService/CheckMembership", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code == http.StatusOK {
		t.Fatalf("public mux served OrganizationPlatformAdminService, want it absent")
	}
}

// TestNewPlatformHTTPMux_DoesNotServeThePublicOrganizationService proves the
// internal-only mux never routes the public OrganizationService: a caller
// that only holds a trusted_system_service claim must not be able to reach
// tenant-facing Organization/membership CRUD through this listener.
func TestNewPlatformHTTPMux_DoesNotServeThePublicOrganizationService(t *testing.T) {
	// Arrange
	mux := newPlatformHTTPMux(connecttest.ProbeServer("/paas.organization.v1.OrganizationPlatformAdminService/CheckMembership"))

	// Act
	req := httptest.NewRequest(http.MethodGet, "/paas.organization.v1.OrganizationService/CreateOrganization", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code == http.StatusOK {
		t.Fatalf("internal mux served the public OrganizationService, want it absent")
	}

	// Act & Assert: the platform path itself is still routed.
	req = connecttest.RPCRequest("/paas.organization.v1.OrganizationPlatformAdminService/CheckMembership")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("platform admin path status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// TestNewHTTPMux_ServesMetricsAndTheServicePath proves the public mux routes
// both the Connect service handler and the /metrics scrape endpoint.
func TestNewHTTPMux_ServesMetricsAndTheServicePath(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.organization.v1.OrganizationService/GetOrganization"))

	// Act & Assert: the service path
	req := connecttest.RPCRequest("/paas.organization.v1.OrganizationService/GetOrganization")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("service path status = %d, want %d", rec.Code, http.StatusOK)
	}

	// Act & Assert: /metrics
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d, want 200", rec.Code)
	}
}
