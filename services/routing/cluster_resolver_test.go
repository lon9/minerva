package routing

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeProjectGetter struct {
	cluster string
	err     error
	calls   int
}

func (f *fakeProjectGetter) GetProject(_ context.Context, in *projectv1.GetProjectRequest, _ ...grpc.CallOption) (*projectv1.Project, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return &projectv1.Project{ProjectId: in.GetProjectId(), ClusterId: f.cluster}, nil
}

func TestProjectClusterResolver_ResolvesAndCachesTheCluster(t *testing.T) {
	// Arrange
	getter := &fakeProjectGetter{cluster: "cluster-a"}
	resolver := NewProjectClusterResolver(getter)

	// Act
	first, err1 := resolver.ClusterID(context.Background(), svcProject)
	second, err2 := resolver.ClusterID(context.Background(), svcProject)

	// Assert
	require.NoError(t, err1)
	require.NoError(t, err2)
	require.Equal(t, "cluster-a", first)
	require.Equal(t, "cluster-a", second)
	require.Equal(t, 1, getter.calls, "a project's cluster never changes, so it is cached")
}

func TestProjectClusterResolver_DoesNotCacheFailuresOrAnEmptyCluster(t *testing.T) {
	// Arrange
	getter := &fakeProjectGetter{err: errors.New("unavailable")}
	resolver := NewProjectClusterResolver(getter)

	// Act
	_, errFail := resolver.ClusterID(context.Background(), svcProject)
	getter.err, getter.cluster = nil, ""
	_, errEmpty := resolver.ClusterID(context.Background(), svcProject)
	getter.cluster = "cluster-a"
	got, errOK := resolver.ClusterID(context.Background(), svcProject)

	// Assert
	require.Error(t, errFail)
	require.Error(t, errEmpty)
	require.NoError(t, errOK)
	require.Equal(t, "cluster-a", got)
}
