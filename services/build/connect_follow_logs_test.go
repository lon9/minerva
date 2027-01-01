package build_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/proto/paas/build/v1/buildv1connect"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func followClient(t *testing.T, s *build.Server) buildv1connect.BuildServiceClient {
	t.Helper()
	rpc := connect.NewServer()
	buildv1connect.RegisterBuildServiceHandler(rpc, s)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return buildv1connect.NewBuildServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL, connecthttp.WithReadMaxBytes(0))))
}

func followRequest() *buildv1.FollowBuildLogsRequest {
	req := &buildv1.FollowBuildLogsRequest{ProjectId: testProject, EnvironmentId: testEnvID, BuildId: "bld-aaaaaaaaaa"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func TestServer_FollowBuildLogs_streamsTheLogToTheCaller(t *testing.T) {
	ops := &fakeBuildOps{logs: []byte("==> build <==\nok\n")}
	client := followClient(t, build.NewServer(ops, authztest.NewAllowAllPermissionChecker()))

	stream, err := client.FollowBuildLogs(connecttest.ClientRequest(context.Background(), followRequest()))
	require.NoError(t, err)
	var got string
	var streamErr error
	for {
		msg, err := stream.Receive()
		if err != nil {
			streamErr = err
			break
		}
		got += msg.GetContent()
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}

	require.NoError(t, streamErr)
	require.Equal(t, "==> build <==\nok\n", got)
	require.Equal(t, "bld-aaaaaaaaaa", ops.gotBuildID)
}

func TestServer_FollowBuildLogs_deniesACallerWithoutTheReadPermission(t *testing.T) {
	ops := &fakeBuildOps{logs: []byte("secret")}
	client := followClient(t, build.NewServer(ops, authztest.NewDenyAllPermissionChecker()))

	stream, err := client.FollowBuildLogs(connecttest.ClientRequest(context.Background(), followRequest()))
	require.NoError(t, err)
	var streamErr error
	for {
		_, err := stream.Receive()
		if err != nil {
			streamErr = err
			break
		}
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(streamErr))
	require.Zero(t, ops.calls)
}

func TestServer_FollowBuildLogs_mapsAMissingLogToFailedPrecondition(t *testing.T) {
	ops := &fakeBuildOps{err: build.ErrLogNotFound}
	client := followClient(t, build.NewServer(ops, authztest.NewAllowAllPermissionChecker()))

	stream, err := client.FollowBuildLogs(connecttest.ClientRequest(context.Background(), followRequest()))
	require.NoError(t, err)
	var streamErr error
	for {
		_, err := stream.Receive()
		if err != nil {
			streamErr = err
			break
		}
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}

	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(streamErr))
}

// blockingOps holds a stream open until released, to fill a Project's slots.
type blockingOps struct {
	fakeBuildOps
	release chan struct{}
	started chan struct{}
}

func (b *blockingOps) FollowBuildLogs(ctx context.Context, _, _, _ string, _ func([]byte) error) error {
	b.started <- struct{}{}
	select {
	case <-b.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestServer_FollowBuildLogs_capsConcurrentStreamsPerProject(t *testing.T) {
	ops := &blockingOps{release: make(chan struct{}), started: make(chan struct{}, 2)}
	client := followClient(t, build.NewServer(ops, authztest.NewAllowAllPermissionChecker(), build.WithFollowLogs(nil, 1, time.Minute)))
	// A server-stream call returns only when the server first writes, so the held
	// stream runs in its own goroutine.
	go func() {
		first, err := client.FollowBuildLogs(connecttest.ClientRequest(context.Background(), followRequest()))
		if err == nil {
			for {
				_, err := first.Receive()
				if err != nil {
					if errors.Is(err, io.EOF) {
						break
					}
					return
				}
			}
		}
	}()
	<-ops.started

	second, err := client.FollowBuildLogs(connecttest.ClientRequest(context.Background(), followRequest()))
	require.NoError(t, err)
	var streamErr error
	for {
		_, err := second.Receive()
		if err != nil {
			streamErr = err
			break
		}
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}

	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(streamErr))
	close(ops.release)
}

// A stream is authenticated only when it opens, so it ends with the token that
// opened it (ADR-0139). The client follows again with a new one.
func TestServer_FollowBuildLogs_endsWhenTheCallersTokenExpires(t *testing.T) {
	// Arrange
	ops := &blockingOps{release: make(chan struct{}), started: make(chan struct{}, 1)}
	client := followClient(t, build.NewServer(ops, authztest.NewAllowAllPermissionChecker()))
	req := followRequest()
	connecttest.Header(req).Set("Authorization", expiredBearer)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Act
	stream, err := client.FollowBuildLogs(connecttest.ClientRequest(ctx, req))
	require.NoError(t, err)
	_, err = stream.Receive()

	// Assert
	require.Equal(t, connect.CodeDeadlineExceeded, connect.CodeOf(err))
	require.NoError(t, ctx.Err(), "the server ended it, not the client")
}

// expiredBearer is an unsigned token whose exp is in the past: {"exp":1}.
const expiredBearer = "Bearer e30.eyJleHAiOjF9.sig"
