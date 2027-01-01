package e2e

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/storage"
	"github.com/lon9/minerva/services/storage/seaweedfs"
	"github.com/lon9/minerva/services/storage/seaweedfs/seaweedfstest"
)

// storagePlatformAdapter lets build.S3LogStore call the real
// storage.PlatformServer in-process, presenting the headers Traefik's
// ForwardAuth injects for the trusted "build" service (the bucket namespace
// comes from them, never from the request).
type storagePlatformAdapter struct {
	server  *storage.PlatformServer
	service string
}

func (a storagePlatformAdapter) EnsureSystemBucket(ctx context.Context, in *storagev1.EnsureSystemBucketRequest, _ ...grpc.CallOption) (*storagev1.EnsureSystemBucketResponse, error) {
	req := in
	ctx, info := connect.NewClientContext(ctx)
	a.trust(info.RequestHeader().Set)
	resp, err := a.server.EnsureSystemBucket(connecttest.ServerContext(ctx), req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (a storagePlatformAdapter) GetSystemBucketCredentials(ctx context.Context, in *storagev1.GetSystemBucketCredentialsRequest, _ ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error) {
	req := in
	ctx, info := connect.NewClientContext(ctx)
	a.trust(info.RequestHeader().Set)
	resp, err := a.server.GetSystemBucketCredentials(connecttest.ServerContext(ctx), req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (a storagePlatformAdapter) trust(set func(key, value string)) {
	set(forwardauth.HeaderPrincipalType, "service_account")
	set(forwardauth.HeaderPrincipalID, "00000000-0000-4000-8000-0000000000b1")
	set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	set(forwardauth.HeaderPrincipalServiceName, a.service)
}

// TestBuildLogStore_RoundTripsThroughRealStorageAndSeaweedFS runs the
// build-controller's S3LogStore (what the Build finalizer's log deletion calls)
// against the real StoragePlatformAdminService handler, SystemBucketService,
// STS issuer and a real SeaweedFS, so the scoped-credential grants Put, Get and
// Delete ask for are checked by the store that enforces them.
func TestBuildLogStore_RoundTripsThroughRealStorageAndSeaweedFS(t *testing.T) {
	// Arrange
	ctx := context.Background()
	endpoint := seaweedfstest.StartSTS(t)
	backend, err := seaweedfs.NewS3Backend(seaweedfs.Config{
		Endpoint: endpoint, AccessKey: seaweedfstest.AdminAccessKey, SecretKey: seaweedfstest.AdminSecretKey,
	})
	require.NoError(t, err)
	issuer, err := seaweedfs.NewSTSIssuer(seaweedfs.STSConfig{
		Endpoint: endpoint, AccessKey: seaweedfstest.AdminAccessKey, SecretKey: seaweedfstest.AdminSecretKey, RoleARN: seaweedfstest.RoleARN,
	})
	require.NoError(t, err)
	platform := storage.NewPlatformServer(storage.NewSystemBucketService(backend, issuer))
	newStore := func() *build.S3LogStore {
		return build.NewS3LogStore(storagePlatformAdapter{server: platform, service: "build"}, endpoint)
	}
	const key = "11111111-1111-4111-8111-111111111111/build-abc.log"

	t.Run("deleting before anything was archived succeeds", func(t *testing.T) {
		// A Build that failed before its logs were archived still runs the
		// finalizer; the bucket does not exist yet.
		err := newStore().Delete(ctx, key)

		require.NoError(t, err)
	})

	t.Run("a stored log is read back and then removed", func(t *testing.T) {
		store := newStore()
		ref, err := store.Put(ctx, key, []byte("step 1\nstep 2\n"))
		require.NoError(t, err)
		require.Equal(t, "s3://sys-build-logs/"+key, ref)

		got, err := store.Get(ctx, key)
		require.NoError(t, err)
		require.Equal(t, "step 1\nstep 2\n", string(got))

		require.NoError(t, store.Delete(ctx, key))
		_, err = store.Get(ctx, key)
		require.ErrorIs(t, err, build.ErrLogNotFound)
	})

	t.Run("deleting an already deleted log succeeds", func(t *testing.T) {
		err := newStore().Delete(ctx, key)

		require.NoError(t, err)
	})
}
