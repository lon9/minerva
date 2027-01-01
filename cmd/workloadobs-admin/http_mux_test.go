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

func TestNewHTTPMux_ServesWorkloadObservabilityServiceAndMetricsButNotServiceOperator(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.workloadobs.v1.WorkloadObservabilityService/GetWorkloadLogs", "/paas.workloadobs.v1.WorkloadObservabilityService/GetWorkloadMetrics"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.workloadobs.v1.WorkloadObservabilityService/GetWorkloadMetrics"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
}

func TestNewHTTPMux_DoesNotServeUsageSource(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.workloadobs.v1.WorkloadObservabilityService/GetWorkloadLogs", "/paas.workloadobs.v1.WorkloadObservabilityService/GetWorkloadMetrics"))

	// Act & Assert
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.UsageSourceService/GetIntervalUsage"),
		"UsageSourceService must stay off the public listener")
}

func TestNewServiceOperatorMux_ServesOnlyInternalServices(t *testing.T) {
	// Arrange
	mux := newServiceOperatorMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		connecttest.ProbeServer("/paas.metering.v1.UsageSourceService/GetIntervalUsage"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.UsageSourceService/GetIntervalUsage"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.workloadobs.v1.WorkloadObservabilityService/GetWorkloadLogs"),
		"the tenant WorkloadObservabilityService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}
