package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
)

func probeHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
}

func statusOf(mux http.Handler, path string) int {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, connecttest.RPCRequest(path))
	return rec.Code
}

func TestNewHTTPMux_ServesTokenEndpointOnlyNotMetricsOrServiceOperator(t *testing.T) {
	mux := newHTTPMux(probeHandler())

	require.Equal(t, http.StatusOK, statusOf(mux, "/token"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"),
		"the token listener is reachable by any docker client; metrics belong on the internal listener")
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
}

func TestNewInternalMux_ServesServiceOperatorAndMetricsButNotTheTokenEndpoint(t *testing.T) {
	mux := newInternalMux(connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog", "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		connecttest.ProbeServer("/paas.metering.v1.UsageSourceService/GetSnapshot"))

	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.UsageSourceService/GetSnapshot"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/token"), "the token endpoint must not be on the internal listener")
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
}

func TestNewAPIMux_ServesRegistryServiceOnlyAndNeverTheTokenEndpoint(t *testing.T) {
	// Arrange: this listener sits behind Traefik's JWT ForwardAuth, which the
	// token endpoint must never inherit (design 5章), nor ServiceOperatorService.
	mux := newAPIMux(connecttest.ProbeServer("/paas.registry.v1.RegistryService/ListRepositories"))

	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.registry.v1.RegistryService/ListRepositories"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/token"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog"))
}

func TestPublicMuxes_NeverServeUsageSource(t *testing.T) {
	// Arrange: usage shows what every tenant does, so only the internal listener may carry it.
	const usagePath = "/paas.metering.v1.UsageSourceService/GetSnapshot"

	// Act & Assert
	require.NotEqual(t, http.StatusOK, statusOf(newHTTPMux(probeHandler()), usagePath))
	require.NotEqual(t, http.StatusOK, statusOf(newAPIMux(connecttest.ProbeServer("/paas.registry.v1.RegistryService/ListRepositories")), usagePath))
}
