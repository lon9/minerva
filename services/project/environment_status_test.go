package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/projectrepo"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

type fakeEnvironmentStatusReader struct {
	statuses map[string]*commonv1.ResourceStatus
	failFor  map[string]bool
}

func (f fakeEnvironmentStatusReader) GetEnvironmentStatus(_ context.Context, _, environmentID, _ string) (*commonv1.ResourceStatus, error) {
	if f.failFor[environmentID] {
		return nil, errors.New("cluster unreachable")
	}
	return f.statuses[environmentID], nil
}

func serverWithStatus(environments *fakeEnvironmentService, reader project.EnvironmentStatusReader) *project.Server {
	return project.NewServer(&fakeProjectService{}, environments, &fakeServiceEnablementService{}, newAllowAllPermissionChecker(),
		project.WithEnvironmentStatus(reader))
}

func TestServer_ListEnvironments_FillsStatusAndSoftFailsPerEnvironment(t *testing.T) {
	// Arrange
	available := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Bootstrapped"}
	environments := &fakeEnvironmentService{listResult: []projectrepo.Environment{
		{ID: "env-ok", ProjectID: "proj-1"}, {ID: "env-down", ProjectID: "proj-1"},
	}}
	s := serverWithStatus(environments, fakeEnvironmentStatusReader{
		statuses: map[string]*commonv1.ResourceStatus{"env-ok": available},
		failFor:  map[string]bool{"env-down": true},
	})

	// Act
	resp, err := s.ListEnvironments(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListEnvironmentsRequest{ProjectId: "proj-1"})))

	// Assert
	require.NoError(t, err, "one unreachable cluster must not fail the list")
	got := resp.GetEnvironments()
	require.Len(t, got, 2)
	require.Equal(t, "Bootstrapped", got[0].GetStatus().GetReason())
	require.Nil(t, got[1].GetStatus(), "an unknown status is left empty")
}

func TestServer_GetEnvironment_FillsStatus(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	s := serverWithStatus(environments, fakeEnvironmentStatusReader{statuses: map[string]*commonv1.ResourceStatus{
		"env-1": {Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "IsolationMissing"},
	}})

	// Act
	resp, err := s.GetEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "IsolationMissing", resp.GetStatus().GetReason())
}

func TestServer_GetEnvironment_WithoutAReaderLeavesStatusEmpty(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	resp, err := s.GetEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	require.NoError(t, err)
	require.Nil(t, resp.GetStatus())
}

// An Environment without a CRD reads AwaitingProvisioning, which is true but misleading when the
// project has no service enabled that could ever create the workload: nothing will happen until one
// is enabled. The status must say so instead.

var awaitingProvisioning = &commonv1.ResourceStatus{
	Phase:   commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
	Reason:  "AwaitingProvisioning",
	Message: "nothing has been created in this Environment yet: its Namespace is created with the first workload (an Application, Function or Database)",
}

func serverWithEnabledServices(environments *fakeEnvironmentService, reader project.EnvironmentStatusReader, enablements *fakeServiceEnablementService) *project.Server {
	return project.NewServer(&fakeProjectService{}, environments, enablements, newAllowAllPermissionChecker(),
		project.WithEnvironmentStatus(reader))
}

func enabled(names ...string) []projectrepo.ServiceEnablement {
	out := make([]projectrepo.ServiceEnablement, 0, len(names))
	for _, n := range names {
		out = append(out, projectrepo.ServiceEnablement{ProjectID: "proj-1", ServiceName: n})
	}
	return out
}

func getEnvironmentStatus(t *testing.T, s *project.Server) *commonv1.ResourceStatus {
	t.Helper()
	resp, err := s.GetEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetEnvironmentRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))
	require.NoError(t, err)
	return resp.GetStatus()
}

func TestServer_GetEnvironment_AwaitingProvisioningWithoutAWorkloadServiceSaysToEnableOne(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	reader := fakeEnvironmentStatusReader{statuses: map[string]*commonv1.ResourceStatus{"env-1": awaitingProvisioning}}
	s := serverWithEnabledServices(environments, reader, &fakeServiceEnablementService{listResult: enabled("registry", "storage")})

	// Act
	status := getEnvironmentStatus(t, s)

	// Assert
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, status.GetPhase())
	require.Equal(t, "NoWorkloadServiceEnabled", status.GetReason())
	for _, name := range []string{"application", "function", "database"} {
		require.Contains(t, status.GetMessage(), name)
	}
}

func TestServer_GetEnvironment_AwaitingProvisioningWithAWorkloadServiceIsLeftAlone(t *testing.T) {
	for _, service := range []string{"application", "function", "database", "config"} {
		t.Run(service, func(t *testing.T) {
			// Arrange
			environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
			reader := fakeEnvironmentStatusReader{statuses: map[string]*commonv1.ResourceStatus{"env-1": awaitingProvisioning}}
			s := serverWithEnabledServices(environments, reader, &fakeServiceEnablementService{listResult: enabled(service)})

			// Act
			status := getEnvironmentStatus(t, s)

			// Assert
			require.Equal(t, "AwaitingProvisioning", status.GetReason())
		})
	}
}

func TestServer_GetEnvironment_KeepsAwaitingProvisioningWhenEnabledServicesCannotBeListed(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	reader := fakeEnvironmentStatusReader{statuses: map[string]*commonv1.ResourceStatus{"env-1": awaitingProvisioning}}
	s := serverWithEnabledServices(environments, reader, &fakeServiceEnablementService{listErr: errors.New("db down")})

	// Act
	status := getEnvironmentStatus(t, s)

	// Assert: an unknown answer must not be reported as "nothing is enabled".
	require.Equal(t, "AwaitingProvisioning", status.GetReason())
}

func TestServer_GetEnvironment_OtherStatusesNeverLookUpEnabledServices(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	available := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Bootstrapped"}
	reader := fakeEnvironmentStatusReader{statuses: map[string]*commonv1.ResourceStatus{"env-1": available}}
	enablements := &fakeServiceEnablementService{}
	s := serverWithEnabledServices(environments, reader, enablements)

	// Act
	status := getEnvironmentStatus(t, s)

	// Assert
	require.Equal(t, "Bootstrapped", status.GetReason())
	require.Zero(t, enablements.listCalls)
}

func TestServer_ListEnvironments_LooksUpEnabledServicesOncePerProject(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{listResult: []projectrepo.Environment{
		{ID: "env-1", ProjectID: "proj-1"}, {ID: "env-2", ProjectID: "proj-1"}, {ID: "env-3", ProjectID: "proj-1"},
	}}
	reader := fakeEnvironmentStatusReader{statuses: map[string]*commonv1.ResourceStatus{
		"env-1": awaitingProvisioning, "env-2": awaitingProvisioning, "env-3": awaitingProvisioning,
	}}
	enablements := &fakeServiceEnablementService{}
	s := serverWithEnabledServices(environments, reader, enablements)

	// Act
	resp, err := s.ListEnvironments(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListEnvironmentsRequest{ProjectId: "proj-1"})))

	// Assert
	require.NoError(t, err)
	for _, e := range resp.GetEnvironments() {
		require.Equal(t, "NoWorkloadServiceEnabled", e.GetStatus().GetReason())
	}
	require.Equal(t, 1, enablements.listCalls)
}

func TestServer_CreateEnvironment_FillsStatus(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{createResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	s := serverWithStatus(environments, fakeEnvironmentStatusReader{statuses: map[string]*commonv1.ResourceStatus{
		"env-1": {Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Bootstrapping"},
	}})

	// Act
	resp, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: "dev"})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "Bootstrapping", resp.GetStatus().GetReason())
}
