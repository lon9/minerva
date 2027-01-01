package clusters_test

import (
	"bytes"
	"context"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/clusters"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli/pkg/clitest"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// fakeAdmin records the requests the clusters commands send and answers with
// canned responses. Unimplemented keeps unexercised RPCs failing loudly.
type fakeAdmin struct {
	projectv1.UnimplementedProjectPlatformAdminServiceServer

	clusters []*projectv1.ClusterInfo

	gotClusterState        *projectv1.SetClusterStateRequest
	gotClusterLimits       *projectv1.UpdateClusterLimitsRequest
	gotClusterVerification *projectv1.RecordClusterVerificationRequest
}

func (f *fakeAdmin) ListClusters(context.Context, *projectv1.ListClustersRequest) (*projectv1.ListClustersResponse, error) {
	return &projectv1.ListClustersResponse{Clusters: f.clusters}, nil
}

func newTestFactory(t *testing.T, admin projectv1.ProjectPlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		projectv1.RegisterProjectPlatformAdminServiceServer(srv, admin)
	})
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, optest.NewRootCmd(clusters.NewCommand(f)), stdout, args...)
}
