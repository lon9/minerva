package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
)

const (
	tenantPath   = "/paas.routing.v1.RoutingService/"
	operatorPath = "/paas.serviceoperator.v1.ServiceOperatorService/"
	platformPath = "/paas.routing.v1.RoutingPlatformAdminService/"
)

func statusOf(mux http.Handler, path string) int {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, connecttest.RPCRequest(path))
	return rec.Code
}

func TestNewHTTPMux_ServesTheTenantAPIAndMetricsButNothingInternal(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.routing.v1.RoutingService/CreateCustomDomain", "/paas.routing.v1.RoutingService/GetCustomDomain"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, tenantPath+"GetCustomDomain"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, operatorPath+"OnProjectDeleted"),
		"ServiceOperatorService must stay off the public listener")
	require.NotEqual(t, http.StatusOK, statusOf(mux, platformPath+"ForceReleaseCustomDomain"),
		"the operator API must stay off the public listener")
}

func TestNewInternalMux_ServesOnlyServiceOperatorAndPlatformAdmin(t *testing.T) {
	// Arrange
	mux := newInternalMux(
		connecttest.ProbeServer(operatorPath+"OnProjectDeleted"),
		connecttest.ProbeServer(platformPath+"BlockHostname"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, operatorPath+"OnProjectDeleted"))
	require.Equal(t, http.StatusOK, statusOf(mux, platformPath+"BlockHostname"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, tenantPath+"CreateCustomDomain"),
		"the tenant API must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}
