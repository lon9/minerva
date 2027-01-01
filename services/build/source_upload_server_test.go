package build_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/services/build"
)

type fakeUploader struct {
	calls     int
	ref       string
	sizeBytes int64
}

func (f *fakeUploader) UploadURL(_ context.Context, _, ref string, sizeBytes int64) (build.PresignedURL, error) {
	f.calls++
	f.ref, f.sizeBytes = ref, sizeBytes
	return build.PresignedURL{URL: "https://s3.example.com/put", Expires: time.Unix(900, 0)}, nil
}

func createUpload(t testing.TB, s *build.Server, size int64, sum string) (*buildv1.SourceUpload, error) {
	return s.CreateSourceUpload(connecttest.WithRequest(t, context.Background(), withCaller(&buildv1.CreateSourceUploadRequest{
		ProjectId: testProject, SizeBytes: size, Sha256: sum,
	})))
}

func TestServer_CreateSourceUpload_ReturnsAReferenceCarryingTheHash(t *testing.T) {
	uploads, authz := &fakeUploader{}, authztest.NewAllowAllPermissionChecker()
	s := build.NewServer(&fakeBuildOps{}, authz, build.WithSourceUploads(uploads))

	resp, err := createUpload(t, s, 42, testSHA)

	require.NoError(t, err)
	require.Equal(t, "build.builds.create", authz.GotPermissionKey)
	require.Equal(t, uploads.ref, resp.GetTarballObjectRef())
	require.True(t, strings.HasSuffix(uploads.ref, "."+testSHA), uploads.ref)
	require.Equal(t, int64(42), uploads.sizeBytes)
	require.Equal(t, "https://s3.example.com/put", resp.GetUploadUrl())
	require.Equal(t, int64(900), resp.GetExpireTime().GetSeconds())
}

func TestServer_CreateSourceUpload_RefusesBadSizesAndHashes(t *testing.T) {
	uploads := &fakeUploader{}
	s := build.NewServer(&fakeBuildOps{}, authztest.NewAllowAllPermissionChecker(), build.WithSourceUploads(uploads))

	for _, tc := range []struct {
		size int64
		sum  string
	}{{0, testSHA}, {-1, testSHA}, {build.MaxSourceBytes + 1, testSHA}, {1, ""}, {1, strings.ToUpper(testSHA)}, {1, testSHA + "0"}} {
		_, err := createUpload(t, s, tc.size, tc.sum)

		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), tc)
	}
	require.Zero(t, uploads.calls)
}

func TestServer_CreateSourceUpload_IsUnimplementedWithoutStorage(t *testing.T) {
	s := build.NewServer(&fakeBuildOps{}, authztest.NewAllowAllPermissionChecker())

	_, err := createUpload(t, s, 1, testSHA)

	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}
