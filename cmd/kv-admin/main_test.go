package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/observability"
)

func TestNewHTTPMux_ServesKVServiceAndMetricsButNothingInternal(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.kv.v1.KVService/CreateKVStore", "/paas.kv.v1.KVService/GetKVStore"))
	status := func(path string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, connecttest.RPCRequest(path))
		return rec.Code
	}

	// Act & Assert
	require.Equal(t, http.StatusOK, status("/paas.kv.v1.KVService/GetKVStore"))
	require.Equal(t, http.StatusOK, status("/metrics"))
	require.NotEqual(t, http.StatusOK, status("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
}

func TestInternalMux_DoesNotServeTheTenantService(t *testing.T) {
	// Arrange
	mux := observability.NewConnectInternalMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))

	// Act
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, connecttest.RPCRequest("/paas.kv.v1.KVService/CreateKVStore"))

	// Assert
	require.Equal(t, http.StatusNotFound, rec.Code)
}
