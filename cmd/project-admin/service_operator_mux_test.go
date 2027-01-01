package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"
)

// TestNewServiceOperatorMux_ServesBothServiceOperatorAndProjectPlatformAdminPaths
// proves the internal-only listener's mux (ADR-0057: ProjectPlatformAdminService
// joins ServiceOperatorService there, mirroring cmd/audit-admin's
// newPlatformHTTPMux) routes each handler at its own path.
func TestNewServiceOperatorMux_ServesBothServiceOperatorAndProjectPlatformAdminPaths(t *testing.T) {
	// Arrange
	mux := newServiceOperatorMux(
		connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		connecttest.ProbeServer("/paas.project.v1.ProjectPlatformAdminService/EnableCoreServicesForInternalProject"))

	// Act & Assert: ServiceOperatorService path
	req := connecttest.RPCRequest("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("service operator path status = %d, want %d", rec.Code, http.StatusOK)
	}

	// Act & Assert: ProjectPlatformAdminService path
	req = connecttest.RPCRequest("/paas.project.v1.ProjectPlatformAdminService/EnableCoreServicesForInternalProject")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("platform admin path status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// TestNewHTTPMux_DoesNotServeProjectPlatformAdminService proves the *public*
// mux (newHTTPMux, behind the Traefik public entrypoint) never routes
// ProjectPlatformAdminService: that service is Operator-only and must stay
// off the public listener (ADR-0057, same boundary as ServiceOperatorService).
func TestNewHTTPMux_DoesNotServeProjectPlatformAdminService(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.project.v1.ProjectService/GetProject"))

	// Act
	req := httptest.NewRequest(http.MethodGet, "/paas.project.v1.ProjectPlatformAdminService/EnableCoreServicesForInternalProject", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code == http.StatusOK {
		t.Fatalf("public mux served ProjectPlatformAdminService, want it absent")
	}
}
