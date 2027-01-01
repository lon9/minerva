package clusterarch_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/clusterarch"
)

func TestValid_acceptsOnlyTheSupportedArchitectures(t *testing.T) {
	for arch, want := range map[string]bool{"amd64": true, "arm64": true, "": false, "linux/amd64": false, "AMD64": false, "386": false} {
		require.Equal(t, want, clusterarch.Valid(arch), "arch %q", arch)
	}
}

func TestSupportsBuildpacks_isFalseOnlyOnArm64(t *testing.T) {
	require.True(t, clusterarch.SupportsBuildpacks(clusterarch.AMD64))
	require.False(t, clusterarch.SupportsBuildpacks(clusterarch.ARM64))
	require.True(t, clusterarch.SupportsBuildpacks(""), "an unknown architecture is left to build-controller to refuse")
}
