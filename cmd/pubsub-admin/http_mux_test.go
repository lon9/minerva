package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
)

const (
	tenantPath   = "/paas.pubsub.v1.PubSubService/"
	operatorPath = "/paas.serviceoperator.v1.ServiceOperatorService/"
	platformPath = "/paas.pubsub.v1.PubSubPlatformAdminService/"
)

func statusOf(mux http.Handler, path string) int {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, connecttest.RPCRequest(path))
	return rec.Code
}

func TestNewHTTPMux_ServesTheTenantAPIAndMetricsButNotServiceOperator(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.pubsub.v1.PubSubService/CreateTopic"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, tenantPath+"CreateTopic"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, operatorPath+"OnProjectDeleted"),
		"ServiceOperatorService must stay off the public listener")
}

func TestNewInternalMux_ServesOnlyServiceOperator(t *testing.T) {
	// Arrange
	mux := newInternalMux(connecttest.ProbeServer(operatorPath + "OnProjectDeleted"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, operatorPath+"OnProjectDeleted"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, tenantPath+"CreateTopic"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}

func TestNewHTTPMux_KeepsThePlatformAdminAPIOffThePublicListener(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.pubsub.v1.PubSubService/CreateTopic"))

	// Act & Assert
	require.NotEqual(t, http.StatusOK, statusOf(mux, platformPath+"SuspendAccount"))
}
