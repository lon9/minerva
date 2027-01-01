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

func TestNewHTTPMux_ServesFunctionServiceAndMetricsButNotServiceOperator(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.function.v1.FunctionService/CreateFunction", "/paas.function.v1.FunctionService/GetFunction"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.function.v1.FunctionService/GetFunction"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
}

func TestNewServiceOperatorMux_ServesOnlyPlatformInternalServices(t *testing.T) {
	// Arrange
	mux := newServiceOperatorMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		connecttest.ProbeServer("/paas.function.v1.FunctionPlatformService/VerifyFunctionOwnership"),
		connecttest.ProbeServer("/paas.function.v1.FunctionPlatformAdminService/ListFunctionsAcrossProjects"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.function.v1.FunctionPlatformService/VerifyFunctionOwnership"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.function.v1.FunctionPlatformAdminService/ListFunctionsAcrossProjects"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.function.v1.FunctionService/CreateFunction"),
		"the tenant FunctionService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}
