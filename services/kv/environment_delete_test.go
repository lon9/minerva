package kv_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/services/kv"
)

// held is a KVStore that stays visible after Delete (the Orchestrator's finalizer holds it).
func held(n int, mutate ...func(*paasv1beta1.KVStore)) *paasv1beta1.KVStore {
	return existingKV(n, "kv", append([]func(*paasv1beta1.KVStore){func(k *paasv1beta1.KVStore) {
		k.Finalizers = []string{paasv1beta1.KVStoreFinalizer}
	}}, mutate...)...)
}

func TestDeleteEnvironmentKVStores_DeletesEveryOneAndReturnsItsUnits(t *testing.T) {
	// Arrange: two kv.small (4 units each)
	c := newClient(t, readyEnvironment(testProject), held(1), held(2))
	quota := &fakeQuota{}

	// Act
	err := newService(t, c, kv.WithQuota(quota)).DeleteEnvironmentKVStores(context.Background(), testProject, testEnvID)

	// Assert
	require.NoError(t, err)
	require.NotNil(t, getKV(t, c, kvID(1)).DeletionTimestamp)
	require.NotNil(t, getKV(t, c, kvID(2)).DeletionTimestamp)
	require.Equal(t, []int{-4, -4}, quota.deltas)
}

func TestDeleteEnvironmentKVStores_AKVStoreAlreadyBeingDeletedReturnsNothingAgain(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), held(1, func(k *paasv1beta1.KVStore) {
		now := metav1Now()
		k.DeletionTimestamp = &now
	}))
	quota := &fakeQuota{}

	// Act
	err := newService(t, c, kv.WithQuota(quota)).DeleteEnvironmentKVStores(context.Background(), testProject, testEnvID)

	// Assert
	require.NoError(t, err)
	require.Empty(t, quota.deltas)
}

func TestDeleteEnvironmentKVStores_AnEnvironmentWithoutACRDHasNothingToDelete(t *testing.T) {
	// Arrange: no Environment object
	c := newClient(t)
	quota := &fakeQuota{}

	// Act
	err := newService(t, c, kv.WithQuota(quota)).DeleteEnvironmentKVStores(context.Background(), testProject, testEnvID)

	// Assert
	require.NoError(t, err)
	require.Empty(t, quota.deltas)
}

func TestDeleteEnvironmentKVStores_RejectsAnEmptyScope(t *testing.T) {
	err := newService(t, newClient(t)).DeleteEnvironmentKVStores(context.Background(), "", testEnvID)
	require.ErrorIs(t, err, kv.ErrInvalidArgument)
}

type fakeEnvDeleter struct {
	err        error
	gotProject string
	gotEnv     string
}

func (f *fakeEnvDeleter) DeleteEnvironmentKVStores(_ context.Context, projectID, environmentID string) error {
	f.gotProject, f.gotEnv = projectID, environmentID
	return f.err
}

func TestServiceOperatorServer_OnEnvironmentDeleted(t *testing.T) {
	req := func() *serviceoperatorv1.OnEnvironmentDeletedRequest {
		return trustedRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1"})
	}
	t.Run("settles the environment", func(t *testing.T) {
		d := &fakeEnvDeleter{}
		_, err := kv.NewServiceOperatorServer(nil, kv.WithEnvironmentDeleter(d)).OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), req()))
		require.NoError(t, err)
		require.Equal(t, "p1", d.gotProject)
		require.Equal(t, "e1", d.gotEnv)
	})
	t.Run("untrusted caller", func(t *testing.T) {
		d := &fakeEnvDeleter{}
		_, err := kv.NewServiceOperatorServer(nil, kv.WithEnvironmentDeleter(d)).OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), ordinaryUserRequest(&serviceoperatorv1.OnEnvironmentDeletedRequest{ProjectId: "p1", EnvironmentId: "e1"})))
		require.Error(t, err)
		require.Empty(t, d.gotProject)
	})
	t.Run("not configured fails explicitly", func(t *testing.T) {
		_, err := kv.NewServiceOperatorServer(nil).OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), req()))
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	})
	t.Run("error mapping", func(t *testing.T) {
		for name, tc := range map[string]struct {
			err  error
			want connect.Code
		}{
			"invalid":  {kv.ErrInvalidArgument, connect.CodeInvalidArgument},
			"mismatch": {envensure.ErrProjectMismatch, connect.CodeFailedPrecondition},
			"other":    {errors.New("boom"), connect.CodeInternal},
		} {
			_, err := kv.NewServiceOperatorServer(nil, kv.WithEnvironmentDeleter(&fakeEnvDeleter{err: tc.err})).OnEnvironmentDeleted(connecttest.WithRequest(t, context.Background(), req()))
			require.Equal(t, tc.want, connect.CodeOf(err), name)
		}
	})
}
