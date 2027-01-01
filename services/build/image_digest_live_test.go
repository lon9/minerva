package build

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// liveRegistryEnv opts in to tests that contact real public registries
// (ADR-0088). They are skipped by default so `go test ./...` stays hermetic.
const liveRegistryEnv = "MINERVA_LIVE_REGISTRY"

func liveResolver(t *testing.T) *RegistryDigestResolver {
	t.Helper()
	if os.Getenv(liveRegistryEnv) == "" {
		t.Skipf("set %s=1 to resolve digests against real registries", liveRegistryEnv)
	}
	return &RegistryDigestResolver{Allowed: map[string]struct{}{"docker.io": {}, "ghcr.io": {}}}
}

func TestRegistryDigestResolver_liveRegistries(t *testing.T) {
	cases := []struct {
		name  string
		image string
	}{
		{"docker.io official image", "alpine:3.20"},
		{"docker.io implicit latest", "busybox"},
		{"docker.io namespaced image", "traefik/whoami:v1.10.3"},
		{"ghcr.io public image", "ghcr.io/fluxcd/flagger:1.45.0"},
	}
	r := liveResolver(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			// Act
			got, err := r.ResolveDigest(ctx, c.image)

			// Assert
			require.NoError(t, err)
			require.Contains(t, got, "@sha256:")
			require.Len(t, got[strings.Index(got, "@sha256:")+len("@sha256:"):], 64)
		})
	}
}

func TestRegistryDigestResolver_liveMissingTagIsImageNotFound(t *testing.T) {
	r := liveResolver(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err := r.ResolveDigest(ctx, "alpine:no-such-tag-minerva")

	require.True(t, errors.Is(err, ErrImageNotFound), "got %v", err)
}
