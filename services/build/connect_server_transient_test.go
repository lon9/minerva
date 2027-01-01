package build_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/lon9/minerva/pkg/authztest"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/services/build"
)

// A read that failed because the Kubernetes API server is struggling is worth
// repeating; a write is left as it was, since it may have taken effect.
func TestKubernetesStallIsUnavailableOnReadsOnly(t *testing.T) {
	stall := fmt.Errorf("build: get build: %w", apierrors.NewInternalError(errors.New("etcdserver: request timed out")))
	ctx := context.Background()
	cases := map[string]struct {
		want connect.Code
		call func(*build.Server) error
	}{
		"GetBuild": {connect.CodeUnavailable, func(s *build.Server) error {
			_, err := s.GetBuild(connecttest.WithRequest(t, ctx, withCaller(&buildv1.GetBuildRequest{})))
			return err
		}},
		"GetBuildLogs": {connect.CodeUnavailable, func(s *build.Server) error {
			_, err := s.GetBuildLogs(connecttest.WithRequest(t, ctx, withCaller(&buildv1.GetBuildLogsRequest{})))
			return err
		}},
		"ListBuilds": {connect.CodeUnavailable, func(s *build.Server) error {
			_, err := s.ListBuilds(connecttest.WithRequest(t, ctx, withCaller(&buildv1.ListBuildsRequest{})))
			return err
		}},
		"CancelBuild": {connect.CodeInternal, func(s *build.Server) error {
			_, err := s.CancelBuild(connecttest.WithRequest(t, ctx, withCaller(&buildv1.CancelBuildRequest{})))
			return err
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := build.NewServer(&fakeBuildOps{err: stall}, authztest.NewAllowAllPermissionChecker())

			err := tc.call(s)

			assert.Equal(t, tc.want, connect.CodeOf(err))
			assert.NotContains(t, err.Error(), "etcdserver")
		})
	}
}
