package build_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

type fakeLogReader struct {
	data   []byte
	err    error
	gotKey string
	calls  int
}

func (f *fakeLogReader) Get(_ context.Context, key string) ([]byte, error) {
	f.calls++
	f.gotKey = key
	return f.data, f.err
}

// blockingLogReader never answers until its context ends, like a bucket behind a
// NetworkPolicy that drops the connection.
type blockingLogReader struct{}

func (blockingLogReader) Get(ctx context.Context, _ string) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func archivedBuild(name, logsRef string) *paasv1beta1.Build {
	b := existingBuild(name, "")
	b.UID = types.UID("uid-" + name)
	b.Status.LogsRef = logsRef
	return b
}

func TestService_GetBuildLogs(t *testing.T) {
	const name = "bld-aaaaaaaaaa"
	archived := archivedBuild(name, "s3://sys-build-logs/x")

	t.Run("returns the archived log read by the build's own object key", func(t *testing.T) {
		logs := &fakeLogReader{data: []byte("==> build <==\nok\n")}
		svc := build.NewService(newClient(t, environment(testProject, true), archived), build.WithLogReader(logs))

		got, err := svc.GetBuildLogs(context.Background(), testProject, testEnvID, name)

		require.NoError(t, err)
		require.Equal(t, []byte("==> build <==\nok\n"), got)
		require.Equal(t, testNS+"/"+name+"-uid-"+name+".log", logs.gotKey)
	})
	t.Run("a build whose log is not archived yet reports ErrLogNotFound without reading the bucket", func(t *testing.T) {
		logs := &fakeLogReader{}
		svc := build.NewService(newClient(t, environment(testProject, true), archivedBuild(name, "")), build.WithLogReader(logs))

		_, err := svc.GetBuildLogs(context.Background(), testProject, testEnvID, name)

		require.ErrorIs(t, err, build.ErrLogNotFound)
		require.Zero(t, logs.calls)
	})
	t.Run("an object missing from the bucket reports ErrLogNotFound", func(t *testing.T) {
		svc := build.NewService(newClient(t, environment(testProject, true), archived), build.WithLogReader(&fakeLogReader{err: build.ErrLogNotFound}))

		_, err := svc.GetBuildLogs(context.Background(), testProject, testEnvID, name)

		require.ErrorIs(t, err, build.ErrLogNotFound)
	})
	t.Run("a bucket that never answers is cut off at the read timeout as ErrLogStoreUnavailable", func(t *testing.T) {
		svc := build.NewService(newClient(t, environment(testProject, true), archived),
			build.WithLogReader(blockingLogReader{}), build.WithLogReadTimeout(50*time.Millisecond))

		start := time.Now()
		_, err := svc.GetBuildLogs(context.Background(), testProject, testEnvID, name)

		require.ErrorIs(t, err, build.ErrLogStoreUnavailable)
		require.Less(t, time.Since(start), 2*time.Second)
	})
	t.Run("a bucket failure is reported as ErrLogStoreUnavailable", func(t *testing.T) {
		svc := build.NewService(newClient(t, environment(testProject, true), archived), build.WithLogReader(&fakeLogReader{err: errors.New("dial tcp: connection refused")}))

		_, err := svc.GetBuildLogs(context.Background(), testProject, testEnvID, name)

		require.ErrorIs(t, err, build.ErrLogStoreUnavailable)
	})
	t.Run("a caller that went away is not reported as an unavailable bucket", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		svc := build.NewService(newClient(t, environment(testProject, true), archived), build.WithLogReader(blockingLogReader{}))

		_, err := svc.GetBuildLogs(ctx, testProject, testEnvID, name)

		require.NotErrorIs(t, err, build.ErrLogStoreUnavailable)
	})
	t.Run("without a configured log reader reports ErrLogsDisabled", func(t *testing.T) {
		svc := build.NewService(newClient(t, environment(testProject, true), archived))

		_, err := svc.GetBuildLogs(context.Background(), testProject, testEnvID, name)

		require.ErrorIs(t, err, build.ErrLogsDisabled)
	})
	t.Run("another project's environment looks like a missing build", func(t *testing.T) {
		logs := &fakeLogReader{data: []byte("secret")}
		svc := build.NewService(newClient(t, environment(testProject, true), archived), build.WithLogReader(logs))

		_, err := svc.GetBuildLogs(context.Background(), "other", testEnvID, name)

		require.ErrorIs(t, err, build.ErrBuildNotFound)
		require.Zero(t, logs.calls)
	})
}
