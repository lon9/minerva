package organizations_test

import (
	"bytes"
	"context"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli-operator/internal/organizations"
	"github.com/lon9/minerva/cli/pkg/clitest"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
)

// fakeAdmin records requests and answers with canned responses.
type fakeAdmin struct {
	organizationv1.UnimplementedOrganizationPlatformAdminServiceServer

	isMember   bool
	role       string
	orgIDs     []string
	memberIDs  []string
	gotCheck   *organizationv1.CheckMembershipRequest
	gotForPrin *organizationv1.ListOrganizationIDsForPrincipalRequest
	gotMembers []*organizationv1.ListMemberPrincipalIDsRequest
	gotEnsure  *organizationv1.EnsurePlatformOrganizationMembershipRequest
}

func (f *fakeAdmin) CheckMembership(_ context.Context, r *organizationv1.CheckMembershipRequest) (*organizationv1.CheckMembershipResponse, error) {
	f.gotCheck = r
	return &organizationv1.CheckMembershipResponse{IsMember: f.isMember, Role: f.role}, nil
}

func (f *fakeAdmin) ListOrganizationIDsForPrincipal(_ context.Context, r *organizationv1.ListOrganizationIDsForPrincipalRequest) (*organizationv1.ListOrganizationIDsForPrincipalResponse, error) {
	f.gotForPrin = r
	return &organizationv1.ListOrganizationIDsForPrincipalResponse{OrganizationIds: f.orgIDs}, nil
}

func (f *fakeAdmin) ListMemberPrincipalIDs(_ context.Context, r *organizationv1.ListMemberPrincipalIDsRequest) (*organizationv1.ListMemberPrincipalIDsResponse, error) {
	f.gotMembers = append(f.gotMembers, r)
	return &organizationv1.ListMemberPrincipalIDsResponse{PrincipalIds: f.memberIDs}, nil
}

func (f *fakeAdmin) EnsurePlatformOrganizationMembership(_ context.Context, r *organizationv1.EnsurePlatformOrganizationMembershipRequest) (*organizationv1.EnsurePlatformOrganizationMembershipResponse, error) {
	f.gotEnsure = r
	return &organizationv1.EnsurePlatformOrganizationMembershipResponse{}, nil
}

func newTestFactory(t *testing.T, admin organizationv1.OrganizationPlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		organizationv1.RegisterOrganizationPlatformAdminServiceServer(srv, admin)
	})
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, optest.NewRootCmd(organizations.NewCommand(f)), stdout, args...)
}
