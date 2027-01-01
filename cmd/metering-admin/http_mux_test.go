package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
)

func statusOf(mux http.Handler, path string) int {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, connecttest.RPCRequest(path))
	return rec.Code
}

func TestNewHTTPMux_ServesMeteringServiceAndMetricsButNothingInternal(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.metering.v1.MeteringService/GetProjectUsage"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.MeteringService/GetProjectUsage"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog"),
		"ServiceOperatorService must stay off the public listener")
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.UsageSourceService/GetSnapshot"),
		"UsageSourceService is a source-side service, never served by Metering itself")
}

func TestNewServiceOperatorMux_ServesServiceOperatorAndPlatformAdminOnly(t *testing.T) {
	// Arrange
	mux := newServiceOperatorMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog"),
		connecttest.ProbeServer("/paas.metering.v1.MeteringPlatformAdminService/ExportUsage", "/paas.metering.v1.MeteringPlatformAdminService/GetCollectorStatus"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.MeteringPlatformAdminService/GetCollectorStatus"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.metering.v1.MeteringService/GetProjectUsage"),
		"the tenant MeteringService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}

func TestNewHTTPMux_NeverServesThePlatformAdminService(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.metering.v1.MeteringService/GetProjectUsage"))

	// Act & Assert
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.MeteringPlatformAdminService/ExportUsage"),
		"the Operator-only service belongs on the internal listener")
}
