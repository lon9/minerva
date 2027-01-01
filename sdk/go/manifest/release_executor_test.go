package manifest

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
	"github.com/lon9/minerva/sdk/go/build"
	"github.com/lon9/minerva/sdk/go/release"
)

type fakeReleaseAPI struct {
	releasev1.UnimplementedReleaseServiceServer
	calls      []string
	promoteErr error
	releases   map[string]*releasev1.Release
}

func (f *fakeReleaseAPI) GetRelease(_ context.Context, req *releasev1.GetReleaseRequest) (*releasev1.Release, error) {
	f.calls = append(f.calls, "get "+req.GetReleaseId())
	r, ok := f.releases[req.GetReleaseId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "no such release")
	}
	return r, nil
}

func (f *fakeReleaseAPI) CreateRelease(context.Context, *releasev1.CreateReleaseRequest) (*releasev1.Release, error) {
	f.calls = append(f.calls, "create")
	return &releasev1.Release{ReleaseId: "r-new"}, nil
}

func (f *fakeReleaseAPI) PromoteRelease(_ context.Context, req *releasev1.PromoteReleaseRequest) (*releasev1.Release, error) {
	f.calls = append(f.calls, "promote "+req.GetProjectId()+"/"+req.GetEnvironmentId()+"/"+req.GetReleaseId())
	return &releasev1.Release{ReleaseId: req.GetReleaseId()}, f.promoteErr
}

type fakeBuildAPI struct {
	buildv1.UnimplementedBuildServiceServer
}

func (fakeBuildAPI) GetBuild(_ context.Context, req *buildv1.GetBuildRequest) (*buildv1.Build, error) {
	return &buildv1.Build{BuildId: req.GetBuildId(), ImageRef: "image-of-" + req.GetBuildId()}, nil
}

func (fakeBuildAPI) ListBuilds(context.Context, *buildv1.ListBuildsRequest) (*buildv1.ListBuildsResponse, error) {
	return &buildv1.ListBuildsResponse{Builds: []*buildv1.Build{{
		BuildId: "b-1",
		Source:  &buildv1.BuildSource{Source: &buildv1.BuildSource_ExistingImage{ExistingImage: releaseImage}},
		Status:  &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
	}}}, nil
}

func releaseExecutor(t *testing.T, api *fakeReleaseAPI) ClientExecutor {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	releasev1.RegisterReleaseServiceServer(srv, api)
	buildv1.RegisterBuildServiceServer(srv, fakeBuildAPI{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return ClientExecutor{Releases: release.NewClient(conn), Build: build.NewClient(conn)}
}

func TestClientExecutor_Release(t *testing.T) {
	res := envScoped(resolved(KindApplication, "api", nil, nil))

	t.Run("creates the release and promotes it", func(t *testing.T) {
		// Arrange
		api := &fakeReleaseAPI{}
		x := releaseExecutor(t, api)

		// Act
		err := x.Release(context.Background(), res, "a1", ReleaseSpec{Image: releaseImage})

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []string{"create", "promote " + res.ProjectID + "/" + res.EnvironmentID + "/r-new"}, api.calls)
	})

	t.Run("says which release was left unpromoted when promoting is refused", func(t *testing.T) {
		api := &fakeReleaseAPI{promoteErr: status.Error(codes.PermissionDenied, "no")}
		x := releaseExecutor(t, api)

		err := x.Release(context.Background(), res, "a1", ReleaseSpec{Image: releaseImage})

		require.ErrorContains(t, err, "r-new")
		assert.Equal(t, codes.PermissionDenied, status.Code(err))
	})
}

// Only the Release the Application points at is what it runs: another one,
// created and not promoted, must never be taken for it.
func TestClientFinder_CurrentRelease(t *testing.T) {
	res := envScoped(resolved(KindApplication, "api", nil, nil))
	release := func(id string, phase commonv1.ResourcePhase, reason string) *releasev1.Release {
		return &releasev1.Release{
			ReleaseId: id, BuildId: "b-" + id, ConfigRef: "cfg-" + id,
			Status: &commonv1.ResourceStatus{Phase: phase, Reason: reason},
		}
	}
	finder := func(t *testing.T, api *fakeReleaseAPI) ClientFinder {
		x := releaseExecutor(t, api)
		return ClientFinder{Release: x.Releases, Build: x.Build}
	}
	awaiting := release("r1", commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "AwaitingPromotion")

	t.Run("reads the referenced release only, even while its status lags", func(t *testing.T) {
		api := &fakeReleaseAPI{releases: map[string]*releasev1.Release{"r1": awaiting}}

		got, err := finder(t, api).CurrentRelease(context.Background(), res, "a1", "r1")

		require.NoError(t, err)
		assert.Equal(t, &CurrentRelease{Image: "image-of-b-r1", ConfigRef: "cfg-r1"}, got)
		assert.Equal(t, []string{"get r1"}, api.calls)
	})

	none := map[string]struct {
		active   string
		releases map[string]*releasev1.Release
	}{
		"nothing is referenced":            {"", nil},
		"the referenced release failed":    {"r1", map[string]*releasev1.Release{"r1": release("r1", commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Failed")}},
		"the referenced release is absent": {"gone", nil},
	}
	for name, tc := range none {
		t.Run("is nil when "+name, func(t *testing.T) {
			got, err := finder(t, &fakeReleaseAPI{releases: tc.releases}).CurrentRelease(context.Background(), res, "a1", tc.active)

			require.NoError(t, err)
			assert.Nil(t, got)
		})
	}
}
