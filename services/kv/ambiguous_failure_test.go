package kv_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/kv"
)

func clientWith(t *testing.T, funcs interceptor.Funcs, objs ...client.Object) client.Client {
	t.Helper()
	return fake.NewClientBuilder().WithScheme(newScheme(t)).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.KVStore{}).WithInterceptorFuncs(funcs).Build()
}

// A create that times out may have been applied: the Secrets must not be removed
// from under a KVStore that exists.
func TestCreateKVStore_LeavesNoStoreBehindWhenTheCreateAnswerIsLost(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	c := clientWith(t, interceptor.Funcs{
		Create: func(ctx context.Context, w client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if err := w.Create(ctx, obj, opts...); err != nil {
				return err
			}
			if _, ok := obj.(*paasv1beta1.KVStore); ok {
				cancel()
				return apierrors.NewTimeoutError("the answer was lost", 1)
			}
			return nil
		},
	}, readyEnvironment(testProject))
	q := &fakeQuota{}

	// Act
	_, err := newService(t, c, kv.WithQuota(q)).CreateKVStore(ctx, createInput("cache", paasv1beta1.KVPlanNano))

	// Assert
	require.Error(t, err)
	var stores paasv1beta1.KVStoreList
	require.NoError(t, c.List(context.Background(), &stores))
	require.Empty(t, stores.Items, "a store without Secrets would never start")
	var secrets corev1.SecretList
	require.NoError(t, c.List(context.Background(), &secrets))
	require.Empty(t, secrets.Items)
}

// Once a Secret holds the new password the Pod has to restart, whatever the
// caller does next.
func TestRotateKVCredentials_RestartsThePodEvenWhenTheCallerGivesUpOrTheWriteFailsOnce(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithCancel(context.Background())
	failures := 1
	c := clientWith(t, interceptor.Funcs{
		Update: func(ctx context.Context, w client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, ok := obj.(*paasv1beta1.KVStore); ok && failures > 0 {
				failures--
				return apierrors.NewServerTimeout(paasv1beta1.GroupVersion.WithResource("kvstores").GroupResource(), "update", 0)
			}
			err := w.Update(ctx, obj, opts...)
			if _, ok := obj.(*corev1.Secret); ok {
				cancel()
			}
			return err
		},
	}, readyEnvironment(testProject))
	s := newService(t, c)
	_, err := s.CreateKVStore(context.Background(), createInput("cache", paasv1beta1.KVPlanNano))
	require.NoError(t, err)

	// Act: the caller is gone after the first Secret.
	err = s.RotateKVCredentials(ctx, testProject, testEnvID, kvID(1))

	// Assert
	require.NoError(t, err)
	require.EqualValues(t, 1, getKV(t, c, kvID(1)).Spec.CredentialsGeneration)
}
