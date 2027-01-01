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

func TestNewHTTPMux_ServesApplicationAndJobServiceAndMetricsButNotServiceOperator(t *testing.T) {
	// Arrange
	mux := newHTTPMux(connecttest.ProbeServer("/paas.application.v1.ApplicationService/CreateApplication", "/paas.application.v1.ApplicationService/GetApplication"), connecttest.ProbeServer("/paas.application.v1.JobService/RunJob"), connecttest.ProbeServer("/paas.application.v1.VolumeService/CreateVolume"), connecttest.ProbeServer("/paas.application.v1.GitCredentialService/CreateGitCredential"), connecttest.ProbeServer("/paas.application.v1.GitHubAppService/CompleteGitHubInstallation"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.application.v1.ApplicationService/GetApplication"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.application.v1.JobService/RunJob"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.application.v1.VolumeService/CreateVolume"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.application.v1.GitCredentialService/CreateGitCredential"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.application.v1.GitHubAppService/CompleteGitHubInstallation"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/metrics"))
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		"ServiceOperatorService must stay off the public listener")
	require.NotEqual(t, http.StatusOK, statusOf(mux, "/paas.application.v1.ApplicationPlatformAdminService/ListOrphanedResources"),
		"the Operator-only ApplicationPlatformAdminService must stay off the public listener")
}

func TestNewServiceOperatorMux_ServesOnlyInternalServices(t *testing.T) {
	// Arrange
	mux := newServiceOperatorMux(
		connecttest.ProbeServer("/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"),
		connecttest.ProbeServer("/paas.application.v1.ApplicationPlatformService/VerifyApplicationOwnership"),
		connecttest.ProbeServer("/paas.application.v1.ApplicationPlatformAdminService/ListOrphanedResources"),
		connecttest.ProbeServer("/paas.metering.v1.UsageSourceService/GetSnapshot"))

	// Act & Assert
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.serviceoperator.v1.ServiceOperatorService/OnProjectServiceEnabled"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.application.v1.ApplicationPlatformService/VerifyApplicationOwnership"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.application.v1.ApplicationPlatformAdminService/ListOrphanedResources"))
	require.Equal(t, http.StatusOK, statusOf(mux, "/paas.metering.v1.UsageSourceService/GetSnapshot"))
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.application.v1.ApplicationService/CreateApplication"),
		"the tenant ApplicationService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.application.v1.JobService/RunJob"),
		"the tenant JobService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.application.v1.GitCredentialService/CreateGitCredential"),
		"the tenant GitCredentialService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/paas.application.v1.GitHubAppService/CompleteGitHubInstallation"),
		"the tenant GitHubAppService must not be reachable through the internal listener")
	require.Equal(t, http.StatusNotFound, statusOf(mux, "/metrics"))
}
