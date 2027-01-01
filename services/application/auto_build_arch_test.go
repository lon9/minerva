package application_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

func directoryWithArch(arch string) *fakeEnvironmentDirectory {
	return &fakeEnvironmentDirectory{envs: map[string]envensure.Info{
		testProject + "/" + testEnvID: {ID: testEnvID, ProjectID: testProject, Name: "Production", ClusterArch: arch},
	}}
}

func setAutoBuild(t *testing.T, arch string, settings *applicationv1.AutoBuildSettings) (*paasv1beta1.Application, error) {
	t.Helper()
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web"))
	settings.Enabled, settings.Url, settings.Branch = true, "https://git.example.com/acme/app.git", "main"
	return updateApplication(t, newService(c, directoryWithArch(arch)), context.Background(),
		updateInput("app-aaaaaaaaaa", &applicationv1.Application{AutoBuild: settings}, "auto_build"))
}

func TestService_UpdateApplication_RefusesBuildpacksAutoBuildOnArm64(t *testing.T) {
	_, err := setAutoBuild(t, "arm64", &applicationv1.AutoBuildSettings{Builder: "buildpacks"})

	require.ErrorIs(t, err, application.ErrInvalidArgument)
	require.ErrorContains(t, err, "arm64")
}

// The webhook reads an empty builder as buildpacks, so on arm64 the choice is
// stored rather than left to that default.
func TestService_UpdateApplication_StoresBuildKitForAnEmptyBuilderOnArm64(t *testing.T) {
	updated, err := setAutoBuild(t, "arm64", &applicationv1.AutoBuildSettings{DockerfilePath: "deploy/Dockerfile"})

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.BuilderBuildKit, updated.Spec.AutoBuild.Builder)
}

func TestService_UpdateApplication_KeepsTheBuilderChoiceOnAmd64(t *testing.T) {
	for builder, crd := range map[string]paasv1beta1.Builder{
		"": "", "buildpacks": paasv1beta1.BuilderBuildpacks, "buildkit": paasv1beta1.BuilderBuildKit,
	} {
		t.Run(builder, func(t *testing.T) {
			updated, err := setAutoBuild(t, "amd64", &applicationv1.AutoBuildSettings{Builder: builder})

			require.NoError(t, err)
			require.Equal(t, crd, updated.Spec.AutoBuild.Builder)
		})
	}
}
