package metering

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// fakeProjectPlatform implements only the RPC the resolver uses.
type fakeProjectPlatform struct {
	projectv1.ProjectPlatformAdminServiceClient
	orgs  map[string]string
	err   error
	sizes []int
}

func (f *fakeProjectPlatform) GetProjectOrganizations(_ context.Context, req *projectv1.GetProjectOrganizationsRequest, _ ...grpc.CallOption) (*projectv1.GetProjectOrganizationsResponse, error) {
	f.sizes = append(f.sizes, len(req.ProjectIds))
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]string{}
	for _, id := range req.ProjectIds {
		if org, ok := f.orgs[id]; ok {
			out[id] = org
		}
	}
	return &projectv1.GetProjectOrganizationsResponse{OrganizationIds: out}, nil
}

func TestProjectOrganizationResolver_ReturnsOnlyKnownProjects(t *testing.T) {
	// Arrange
	rpc := &fakeProjectPlatform{orgs: map[string]string{"p1": "org-a"}}
	r := NewProjectOrganizationResolver(rpc)

	// Act
	got, err := r.Resolve(context.Background(), []string{"p1", "ghost"})

	// Assert
	require.NoError(t, err)
	require.Equal(t, map[string]string{"p1": "org-a"}, got)
}

func TestProjectOrganizationResolver_SplitsLargeBatchesToTheServerLimit(t *testing.T) {
	// Arrange
	rpc := &fakeProjectPlatform{orgs: map[string]string{}}
	ids := make([]string, 1200)
	for i := range ids {
		ids[i] = fmt.Sprintf("p%d", i)
		rpc.orgs[ids[i]] = "org-a"
	}

	// Act
	got, err := NewProjectOrganizationResolver(rpc).Resolve(context.Background(), ids)

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1200)
	require.Equal(t, []int{500, 500, 200}, rpc.sizes)
}

func TestProjectOrganizationResolver_SendsNothingForNoProjects(t *testing.T) {
	// Arrange
	rpc := &fakeProjectPlatform{}

	// Act
	got, err := NewProjectOrganizationResolver(rpc).Resolve(context.Background(), nil)

	// Assert
	require.NoError(t, err)
	require.Empty(t, got)
	require.Empty(t, rpc.sizes)
}

func TestProjectOrganizationResolver_FailsAsAWholeWhenAnyBatchFails(t *testing.T) {
	// Arrange: a partial answer would silently mark the rest "unknown".
	rpc := &fakeProjectPlatform{err: errors.New("project-admin unreachable")}

	// Act
	got, err := NewProjectOrganizationResolver(rpc).Resolve(context.Background(), []string{"p1"})

	// Assert
	require.Error(t, err)
	require.Nil(t, got)
}
