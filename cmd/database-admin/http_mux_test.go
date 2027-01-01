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

func TestNewHTTPMux_ServesDatabaseServiceAndMetricsButNothingInternal(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.database.v1.DatabaseService/CreateDatabase", "/paas.database.v1.DatabaseService/GetDatabase"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.database.v1.DatabaseService/GetDatabase"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.database.v1.DatabasePlatformAdminService/ForceStopDatabase"),
		"the Operator-only surface must stay off the public listener")
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.UsageSourceService/GetSnapshot"),
		"UsageSourceService must stay off the public listener")
}

func TestNewServiceOperatorMux_ServesOnlyPlatformInternalServices(t *testing.T) {
	// Arrange
	mux := newServiceOperatorMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		connecttest.ProbeServer("/paas.database.v1.DatabasePlatformAdminService/ForceStopDatabase", "/paas.database.v1.DatabasePlatformAdminService/ListDatabasesAcrossProjects"),
		connecttest.ProbeServer("/paas.metering.v1.UsageSourceService/GetSnapshot"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.database.v1.DatabasePlatformAdminService/ListDatabasesAcrossProjects"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.UsageSourceService/GetSnapshot"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.database.v1.DatabaseService/CreateDatabase"),
		"the tenant DatabaseService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}
