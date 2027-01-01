package projects_test

import (
	"bytes"
	"context"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli-operator/internal/projects"
	"github.com/lon9/minerva/cli/pkg/clitest"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// fakeAdmin records the requests the projects commands send and answers
// with canned responses. Unimplemented keeps unexercised RPCs failing loudly.
type fakeAdmin struct {
	projectv1.UnimplementedProjectPlatformAdminServiceServer

	state         *projectv1.GetProjectStateResponse
	missing       *projectv1.FindMissingResourcesResponse
	orgs          *projectv1.GetProjectOrganizationsResponse
	deletions     []*projectv1.ProjectDeletionSummary
	deletion      *projectv1.GetProjectDeletionResponse
	alerts        []*projectv1.FiringAlert
	gotState      *projectv1.GetProjectStateRequest
	gotMissing    *projectv1.FindMissingResourcesRequest
	gotOrgs       *projectv1.GetProjectOrganizationsRequest
	gotListFilter *projectv1.ListProjectDeletionsRequest
	gotRetry      *projectv1.RetryProjectDeletionTaskRequest
	gotSkip       *projectv1.SkipProjectDeletionTaskRequest
	gotDeletion   *projectv1.GetProjectDeletionRequest
	gotQuota      *projectv1.ReserveQuotaRequest
}

func (f *fakeAdmin) GetProjectState(_ context.Context, r *projectv1.GetProjectStateRequest) (*projectv1.GetProjectStateResponse, error) {
	f.gotState = r
	return f.state, nil
}

func (f *fakeAdmin) FindMissingResources(_ context.Context, r *projectv1.FindMissingResourcesRequest) (*projectv1.FindMissingResourcesResponse, error) {
	f.gotMissing = r
	return f.missing, nil
}

func (f *fakeAdmin) GetProjectOrganizations(_ context.Context, r *projectv1.GetProjectOrganizationsRequest) (*projectv1.GetProjectOrganizationsResponse, error) {
	f.gotOrgs = r
	return f.orgs, nil
}

func (f *fakeAdmin) ListProjectDeletions(_ context.Context, r *projectv1.ListProjectDeletionsRequest) (*projectv1.ListProjectDeletionsResponse, error) {
	f.gotListFilter = r
	return &projectv1.ListProjectDeletionsResponse{Deletions: f.deletions}, nil
}

func (f *fakeAdmin) GetProjectDeletion(_ context.Context, r *projectv1.GetProjectDeletionRequest) (*projectv1.GetProjectDeletionResponse, error) {
	f.gotDeletion = r
	return f.deletion, nil
}

func (f *fakeAdmin) RetryProjectDeletionTask(_ context.Context, r *projectv1.RetryProjectDeletionTaskRequest) (*projectv1.RetryProjectDeletionTaskResponse, error) {
	f.gotRetry = r
	return &projectv1.RetryProjectDeletionTaskResponse{}, nil
}

func (f *fakeAdmin) SkipProjectDeletionTask(_ context.Context, r *projectv1.SkipProjectDeletionTaskRequest) (*projectv1.SkipProjectDeletionTaskResponse, error) {
	f.gotSkip = r
	return &projectv1.SkipProjectDeletionTaskResponse{}, nil
}

func (f *fakeAdmin) ReserveQuota(_ context.Context, r *projectv1.ReserveQuotaRequest) (*projectv1.ReserveQuotaResponse, error) {
	f.gotQuota = r
	return &projectv1.ReserveQuotaResponse{Reserved: r.GetDelta()}, nil
}

func newTestFactory(t *testing.T, admin projectv1.ProjectPlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		projectv1.RegisterProjectPlatformAdminServiceServer(srv, admin)
	})
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, optest.NewRootCmd(projects.NewCommand(f)), stdout, args...)
}

func (f *fakeAdmin) ListFiringAlerts(context.Context, *projectv1.ListFiringAlertsRequest) (*projectv1.ListFiringAlertsResponse, error) {
	return &projectv1.ListFiringAlertsResponse{Alerts: f.alerts}, nil
}
