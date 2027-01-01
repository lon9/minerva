package secret_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/authztest"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/secret"
)

func TestLimiterIsAPerKeyTokenBucket(t *testing.T) {
	now := time.Unix(1000, 0)
	l := secret.NewLimiter(1, 2, func() time.Time { return now })

	require.True(t, l.Allow("a"))
	require.True(t, l.Allow("a"))
	require.False(t, l.Allow("a"), "burst spent")
	require.True(t, l.Allow("b"), "another principal has its own bucket")
	now = now.Add(time.Second)
	require.True(t, l.Allow("a"), "refilled")
	require.False(t, l.Allow("a"))
}

func TestLimiterForgetsIdleKeys(t *testing.T) {
	now := time.Unix(1000, 0)
	l := secret.NewLimiter(1, 2, func() time.Time { return now })
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
	}
	now = now.Add(time.Hour)

	l.Allow("d")

	require.Equal(t, 1, l.Len())
}

func TestAccessIsRateLimitedPerPrincipal(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	now := time.Unix(1000, 0)
	server := secret.NewServer(newService(t, store), authztest.NewAllowAllPermissionChecker(),
		secret.WithAccessLimiter(secret.NewLimiter(1, 1, func() time.Time { return now })))
	access := func(principal string) error {
		req := request(&secretv1.AccessSecretVersionRequest{ProjectId: testProject, SecretName: "s"})
		connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, principal)
		_, err := server.AccessSecretVersion(connecttest.WithRequest(t, ctx, req))
		return err
	}

	require.Equal(t, connect.CodeNotFound, connect.CodeOf(access("p1")))
	calls := store.calls
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(access("p1")))
	require.Equal(t, calls, store.calls, "a limited read touches nothing")
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(access("p2")))
}
