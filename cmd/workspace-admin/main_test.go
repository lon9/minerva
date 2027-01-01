package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/observability"
)

func TestNewHTTPMux_ServesWorkspaceServiceAndMetricsButNothingInternal(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.workspace.v1.WorkspaceService/CreateWorkspace", "/paas.workspace.v1.WorkspaceService/GetWorkspace"))
	status := func(path string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, connecttest.RPCRequest(path))
		return rec.Code
	}

	// Act & Assert
	require.Equal(t, http.StatusOK, status("/paas.workspace.v1.WorkspaceService/GetWorkspace"))
	require.Equal(t, http.StatusOK, status("/metrics"))
	require.NotEqual(t, http.StatusOK, status("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
}

func TestInternalMux_DoesNotServeTheTenantService(t *testing.T) {
	// Arrange
	mux := observability.NewConnectInternalMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))

	// Act
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/paas.workspace.v1.WorkspaceService/CreateWorkspace", nil))

	// Assert
	require.Equal(t, http.StatusNotFound, rec.Code)
}
