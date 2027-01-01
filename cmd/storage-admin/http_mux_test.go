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

func TestNewHTTPMux_ServesStorageServiceAndMetricsButNotServiceOperator(t *testing.T) {
	mux := newHTTPMux(connecttest.ProbeServer("/paas.storage.v1.StorageService/CreateBucket", "/paas.storage.v1.StorageService/GetBucket"))

	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.storage.v1.StorageService/GetBucket"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
}

func TestNewInternalMux_ServesServiceOperatorAndStoragePlatformAdminOnly(t *testing.T) {
	mux := newInternalMux(
		connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		connecttest.ProbeServer("/paas.storage.v1.StoragePlatformAdminService/EnsureSystemBucket"),
	)

	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.storage.v1.StoragePlatformAdminService/EnsureSystemBucket"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.storage.v1.StorageService/CreateBucket"),
		"the tenant StorageService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}

func TestNewHTTPMux_DoesNotServeStoragePlatformAdmin(t *testing.T) {
	mux := newHTTPMux(connecttest.ProbeServer("/paas.storage.v1.StorageService/CreateBucket", "/paas.storage.v1.StorageService/GetBucket"))

	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.storage.v1.StoragePlatformAdminService/EnsureSystemBucket"),
		"StoragePlatformAdminService must stay off the public listener")
}
