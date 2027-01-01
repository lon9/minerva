package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

type fakeImageUsage struct {
	usage application.ImageUsage
	err   error

	gotProject, gotRepository, gotDigest string
}

func (f *fakeImageUsage) Find(_ context.Context, projectID, repository, digest string) (application.ImageUsage, error) {
	f.gotProject, f.gotRepository, f.gotDigest = projectID, repository, digest
	return f.usage, f.err
}

func imageUsageRequest() *applicationv1.FindWorkloadsUsingImageRequest {
	return &applicationv1.FindWorkloadsUsingImageRequest{ProjectId: "proj-1", Repository: "web", Digest: "sha256:abc"}
}

func TestPlatformServer_FindWorkloadsUsingImage_ReturnsTheUsersAndTheTotal(t *testing.T) {
	// Arrange
	f := &fakeImageUsage{usage: application.ImageUsage{
		Total: 3,
		Users: []application.ImageUser{{EnvironmentID: "e1", Kind: "Release", WorkloadID: "a1", VersionID: "r1", Phase: "Active"}},
	}}
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithImageUsage(f))

	// Act
	resp, err := s.FindWorkloadsUsingImage(connecttest.WithRequest(t, context.Background(), trustedRequest(imageUsageRequest())))

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(3), resp.GetTotal())
	require.Len(t, resp.GetUsers(), 1)
	require.Equal(t, "r1", resp.GetUsers()[0].GetVersionId())
	require.Equal(t, []string{"proj-1", "web", "sha256:abc"}, []string{f.gotProject, f.gotRepository, f.gotDigest})
}

func TestPlatformServer_FindWorkloadsUsingImage_RefusesACallerThatIsNotATrustedService(t *testing.T) {
	f := &fakeImageUsage{}
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithImageUsage(f))

	_, err := s.FindWorkloadsUsingImage(connecttest.WithRequest(t, context.Background(), imageUsageRequest()))

	require.Error(t, err)
	require.Empty(t, f.gotProject, "the lookup must not run for an unauthorized caller")
}

func TestPlatformServer_FindWorkloadsUsingImage_MapsFailures(t *testing.T) {
	t.Run("not configured is FAILED_PRECONDITION", func(t *testing.T) {
		s := application.NewPlatformServer(&fakeApplicationGetter{})
		_, err := s.FindWorkloadsUsingImage(connecttest.WithRequest(t, context.Background(), trustedRequest(imageUsageRequest())))
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	})
	t.Run("missing repository is INVALID_ARGUMENT", func(t *testing.T) {
		s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithImageUsage(&fakeImageUsage{}))
		_, err := s.FindWorkloadsUsingImage(connecttest.WithRequest(t, context.Background(), trustedRequest(&applicationv1.FindWorkloadsUsingImageRequest{ProjectId: "p"})))
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	})
	t.Run("a cluster that cannot be searched is UNAVAILABLE and hides the cause", func(t *testing.T) {
		s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithImageUsage(&fakeImageUsage{err: errors.New("cluster b: dial secret-host")}))
		_, err := s.FindWorkloadsUsingImage(connecttest.WithRequest(t, context.Background(), trustedRequest(imageUsageRequest())))
		require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		require.NotContains(t, err.Error(), "secret-host")
	})
}
