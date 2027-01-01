package build_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/clusterarch"
	"github.com/lon9/minerva/services/build"
)

// arm64Config is an arm64 cluster's wiring: it has no Buildpacks images at all.
func arm64Config() build.ReconcilerConfig {
	cfg := reconcilerConfig()
	cfg.Arch = clusterarch.ARM64
	cfg.BuildpacksImage, cfg.BuildpacksRunImage = "", ""
	return cfg
}

func TestReconcilerConfig_arm64NeedsNoBuildpacksImages(t *testing.T) {
	require.NoError(t, arm64Config().Validate())
}

func TestReconcilerConfig_amd64StillNeedsBuildpacksImages(t *testing.T) {
	for _, arch := range []string{"", clusterarch.AMD64} {
		cfg := arm64Config()
		cfg.Arch = arch

		require.Error(t, cfg.Validate(), "arch %q", arch)
	}
}

func TestReconcilerConfig_rejectsAnUnknownArch(t *testing.T) {
	cfg := reconcilerConfig()
	cfg.Arch = "riscv64"

	require.ErrorContains(t, cfg.Validate(), "riscv64")
}

func TestNewPod_arm64RefusesEveryBuildpacksBuild(t *testing.T) {
	// A values file shared between clusters may still configure the function
	// builder; the architecture must refuse it anyway.
	cfg := arm64Config()
	cfg.FunctionBuildpacks = build.BuildpacksProfileConfig{Image: "gcr.io/buildpacks/builder:google-24", RunImage: "gcr.io/buildpacks/google-24/run:latest", UID: 33, GID: 33}
	function := gitBuild(paasv1beta1.BuilderBuildpacks)
	function.Spec.BuildpacksProfile = paasv1beta1.BuildpacksProfileFunction

	for name, b := range map[string]*paasv1beta1.Build{"default profile": gitBuild(paasv1beta1.BuilderBuildpacks), "function profile": function} {
		t.Run(name, func(t *testing.T) {
			_, err := build.NewPod(b, cfg)

			require.ErrorIs(t, err, build.ErrUnsupportedSource)
			require.ErrorContains(t, err, "arm64")
		})
	}
}

func TestNewPod_arm64BuildsWithBuildKit(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), arm64Config())

	require.NoError(t, err)
	for _, c := range pod.Spec.InitContainers {
		require.NotEqual(t, "run-image", c.Name)
	}
}
