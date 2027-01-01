package build_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	registryv1 "github.com/lon9/minerva/proto/paas/registry/v1"
	"github.com/lon9/minerva/services/build"
)

type fakeRegistryClient struct {
	got *registryv1.DeleteTagRequest
	err error
}

func (f *fakeRegistryClient) DeleteTag(_ context.Context, in *registryv1.DeleteTagRequest, _ ...grpc.CallOption) (*registryv1.DeleteTagResponse, error) {
	f.got = in
	return &registryv1.DeleteTagResponse{}, f.err
}

func TestRegistryTagDeleter_deletesTheNamedTag(t *testing.T) {
	c := &fakeRegistryClient{}

	err := build.NewRegistryTagDeleter(c).DeleteTag(context.Background(), "proj-1", "web", "build-b1")

	require.NoError(t, err)
	require.Equal(t, "proj-1", c.got.GetProjectId())
	require.Equal(t, "web", c.got.GetRepositoryName())
	require.Equal(t, "build-b1", c.got.GetTagName())
}

func TestRegistryTagDeleter_missingTagOrRepositoryIsSuccess(t *testing.T) {
	// Arrange: cleanup is retried and may follow a repository deletion.
	c := &fakeRegistryClient{err: status.Error(codes.NotFound, "no such tag")}

	err := build.NewRegistryTagDeleter(c).DeleteTag(context.Background(), "proj-1", "web", "build-b1")

	require.NoError(t, err)
}

func TestRegistryTagDeleter_otherErrorsAreReturned(t *testing.T) {
	for name, cause := range map[string]error{
		"permission denied": status.Error(codes.PermissionDenied, "no tagCleaner binding"),
		"unavailable":       status.Error(codes.Unavailable, "registry-admin down"),
		"plain":             errors.New("boom"),
	} {
		t.Run(name, func(t *testing.T) {
			err := build.NewRegistryTagDeleter(&fakeRegistryClient{err: cause}).DeleteTag(context.Background(), "p", "r", "t")

			require.Error(t, err)
		})
	}
}
