package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
)

const (
	tenantPath   = "/paas.ai.v1.AiService/"
	operatorPath = "/paas.ai.v1.AiOperatorService/"
	svcOperPath  = "/paas.serviceoperator.v1.ServiceOperatorService/"
)

func statusOf(mux http.Handler, path string) int {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, connecttest.RPCRequest(path))
	return rec.Code
}

func TestNewHTTPMux_ServesCredentialAPIsAndMetricsButNotServiceOperator(t *testing.T) {
	// Arrange
	mux := newHTTPMux(
		connecttest.ProbeServer(tenantPath+"CreateAiCredential"),
		connecttest.ProbeServer(operatorPath+"CreateOperatorAiCredential"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, tenantPath+"CreateAiCredential"))
	require.Equal(t, http.StatusOK, statusOf(mux, operatorPath+"CreateOperatorAiCredential"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, svcOperPath+"OnProjectDeleted"),
		"ServiceOperatorService must stay off the public listener")
}

func TestNewInternalMux_ServesOnlyServiceOperator(t *testing.T) {
	// Arrange
	mux := newInternalMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectDeleted"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, svcOperPath+"OnProjectDeleted"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, tenantPath+"CreateAiCredential"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, operatorPath+"CreateOperatorAiCredential"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}
