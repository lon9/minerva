package build_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/build"
)

type archDirectory struct {
	arch  string
	err   error
	calls int
}

func (d *archDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	d.calls++
	if d.err != nil {
		return envensure.Info{}, d.err
	}
	return envensure.Info{ID: environmentID, ProjectID: projectID, ClusterArch: d.arch}, nil
}

func TestService_TriggerBuild_RefusesBuildpacksOnAnArm64Cluster(t *testing.T) {
	svc := build.NewService(newClient(t, environment(testProject, true)), build.WithEnvironmentArch(&archDirectory{arch: "arm64"}))
	in := triggerInput()
	in.Builder = paasv1beta1.BuilderBuildpacks

	_, err := svc.TriggerBuild(context.Background(), in)

	require.ErrorIs(t, err, build.ErrInvalidArgument)
	require.ErrorContains(t, err, "arm64")
}

func TestService_TriggerBuild_AllowsBuildKitOnArm64AndBuildpacksOnAmd64(t *testing.T) {
	for _, tc := range []struct {
		arch    string
		builder paasv1beta1.Builder
	}{
		{"arm64", paasv1beta1.BuilderBuildKit},
		{"amd64", paasv1beta1.BuilderBuildpacks},
		{"", paasv1beta1.BuilderBuildpacks},
	} {
		t.Run(tc.arch+"/"+string(tc.builder), func(t *testing.T) {
			svc := build.NewService(newClient(t, environment(testProject, true)), build.WithEnvironmentArch(&archDirectory{arch: tc.arch}))
			in := triggerInput()
			in.Builder = tc.builder

			_, err := svc.TriggerBuild(context.Background(), in)

			require.NoError(t, err)
		})
	}
}

func TestService_TriggerBuild_FailsWhenTheClusterArchCannotBeRead(t *testing.T) {
	down := errors.New("project service is down")
	svc := build.NewService(newClient(t, environment(testProject, true)), build.WithEnvironmentArch(&archDirectory{err: down}))
	in := triggerInput()
	in.Builder = paasv1beta1.BuilderBuildpacks

	_, err := svc.TriggerBuild(context.Background(), in)

	require.ErrorIs(t, err, down)
}
