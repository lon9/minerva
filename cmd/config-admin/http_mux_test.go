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

func TestNewHTTPMux_ServesConfigServiceAndMetricsButNotServiceOperator(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.config.v1.ConfigService/CreateConfigRevision", "/paas.config.v1.ConfigService/GetConfigRevision"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.config.v1.ConfigService/GetConfigRevision"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
}

func TestNewServiceOperatorMux_ServesOnlyServiceOperator(t *testing.T) {
	// Arrange
	mux := newServiceOperatorMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.config.v1.ConfigService/CreateConfigRevision"),
		"the tenant ConfigService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}
