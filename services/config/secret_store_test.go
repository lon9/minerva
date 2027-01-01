package config_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/lon9/minerva/services/config"
)

func TestK8sSecretStore_PutCreatesAnImmutableOpaqueSecret(t *testing.T) {
	// Arrange
	c := newClient(t)
	store := config.NewK8sSecretStore(c)
	ref := config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}

	// Act
	err := store.Put(context.Background(), ref, map[string]string{"DB_PASSWORD": "hunter2"})

	// Assert
	require.NoError(t, err)
	var got corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "cfg-app-1"}, &got))
	require.NotNil(t, got.Immutable)
	require.True(t, *got.Immutable)
	require.Equal(t, corev1.SecretTypeOpaque, got.Type)
	require.Equal(t, "hunter2", got.StringData["DB_PASSWORD"])
}

func TestK8sSecretStore_PutNeverOverwrites(t *testing.T) {
	// Arrange
	c := newClient(t)
	store := config.NewK8sSecretStore(c)
	ref := config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}
	require.NoError(t, store.Put(context.Background(), ref, map[string]string{"K": "first"}))

	// Act
	err := store.Put(context.Background(), ref, map[string]string{"K": "second"})

	// Assert
	require.ErrorIs(t, err, config.ErrSecretExists)
	var got corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "cfg-app-1"}, &got))
	require.Equal(t, "first", got.StringData["K"])
}

func TestK8sSecretStore_DeleteIsIdempotent(t *testing.T) {
	// Arrange
	c := newClient(t)
	store := config.NewK8sSecretStore(c)
	ref := config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}
	require.NoError(t, store.Put(context.Background(), ref, map[string]string{"K": "v"}))

	// Act / Assert
	require.NoError(t, store.Delete(context.Background(), ref))
	require.NoError(t, store.Delete(context.Background(), ref), "deleting a missing secret is not an error")
}

func TestK8sSecretStore_ListReportsOnlySecretsItWrote(t *testing.T) {
	// Arrange
	c := newClient(t, &corev1.Secret{Name: "tenant-secret", Namespace: testNS})
	store := config.NewK8sSecretStore(c)
	ref := config.SecretRef{Namespace: testNS, Name: "cfg-app-1"}
	require.NoError(t, store.Put(context.Background(), ref, map[string]string{"K": "v"}))
	other := config.SecretRef{Namespace: "env-other", Name: "cfg-app-1"}
	require.NoError(t, store.Put(context.Background(), other, map[string]string{"K": "v"}))

	// Act: only the asked Namespace is listed
	got, err := store.List(context.Background(), testNS)

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, ref, got[0].Ref)
}
