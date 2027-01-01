package build

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/lon9/minerva/proto/paas/build/v1/buildv1connect"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/keyedlimit"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/tokenlifetime"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
)

const (
	// defaultFollowPerProject caps the log streams one Project holds open: each
	// keeps a request open through the workload cluster's apiserver (ADR-0138).
	defaultFollowPerProject = 5
	// defaultFollowMaxDuration is ADR-0083's 60 minute Build ceiling plus slack.
	defaultFollowMaxDuration = 65 * time.Minute
)

// WithFollowLogs sets how FollowBuildLogs finds a Build's workload cluster and
// bounds a stream. Non-positive limits keep the defaults. Without a lookup the
// request's context is used as it is (a single-cluster setup).
func WithFollowLogs(lookup kubeclient.EnvironmentClusterLookup, perProject int, maxDuration time.Duration) ServerOption {
	return func(s *Server) {
		s.clusterLookup = lookup
		if perProject > 0 {
			s.follows = keyedlimit.New(perProject)
		}
		if maxDuration > 0 {
			s.followMax = maxDuration
		}
	}
}

// FollowBuildLogs streams a Build's log (ADR-0138). It needs the same permission
// as GetBuildLogs.
func (s *Server) FollowBuildLogs(ctx context.Context, req *buildv1.FollowBuildLogsRequest, stream buildv1connect.BuildServiceFollowBuildLogsServerStream) error {
	msg := req
	if err := s.requirePermission(ctx, msg.GetProjectId(), PermissionBuildsRead); err != nil {
		return err
	}
	release, ok := s.follows.Acquire(msg.GetProjectId())
	if !ok {
		return connect.NewError(connect.CodeResourceExhausted, "build: too many concurrent log streams for this project")
	}
	defer release()

	if s.clusterLookup != nil {
		ctx = kubeclient.WithClusterLookup(ctx, func(ctx context.Context) (string, error) {
			return s.clusterLookup(ctx, msg.GetProjectId(), msg.GetEnvironmentId())
		})
	}
	// The stream is authenticated only now, so it ends with the token (ADR-0139).
	var authorization string
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		authorization = info.RequestHeader().Get("Authorization")
	}
	ctx, cancel := context.WithTimeout(ctx, tokenlifetime.Remaining(authorization, time.Now(), s.followMax))
	defer cancel()

	err := s.ops.FollowBuildLogs(ctx, msg.GetProjectId(), msg.GetEnvironmentId(), msg.GetBuildId(), func(p []byte) error {
		return stream.Send(&buildv1.FollowBuildLogsResponse{Content: strings.ToValidUTF8(string(p), "�")})
	})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, "build: log stream reached its maximum duration or the access token expired; follow again to continue")
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, err.Error()).WithCause(err)
	}
	return s.connectError(ctx, err)
}
