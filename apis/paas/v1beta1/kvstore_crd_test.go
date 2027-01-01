package v1beta1_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newKVStore(mutate func(*paasv1beta1.KVStoreSpec)) *paasv1beta1.KVStore {
	kv := &paasv1beta1.KVStore{
		ObjectMeta: metav1.ObjectMeta{Name: "kv-abcdefghij", Namespace: "default"},
		Spec: paasv1beta1.KVStoreSpec{
			Name: "sessions", DisplayName: "Sessions", Plan: paasv1beta1.KVPlanSmall,
		},
	}
	if mutate != nil {
		mutate(&kv.Spec)
	}
	return kv
}

func TestKVStoreCRD_appliesTheDocumentedDefaults(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	kv := newKVStore(nil)

	// Act
	require.NoError(t, c.Create(context.Background(), kv))

	// Assert
	var got paasv1beta1.KVStore
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(kv), &got))
	require.Equal(t, paasv1beta1.KVEvictionAllKeysLRU, got.Spec.EvictionPolicy)
	require.Equal(t, paasv1beta1.KVPersistenceNone, got.Spec.Persistence)
	require.False(t, got.Spec.Suspended)
}

func TestKVStoreCRD_rejectsValuesOutsideTheAllowedSets(t *testing.T) {
	cases := map[string]func(*paasv1beta1.KVStoreSpec){
		"unknown plan":          func(s *paasv1beta1.KVStoreSpec) { s.Plan = "kv.huge" },
		"unknown eviction":      func(s *paasv1beta1.KVStoreSpec) { s.EvictionPolicy = "allkeys-random" },
		"persistence not NONE":  func(s *paasv1beta1.KVStoreSpec) { s.Persistence = "AOF" },
		"empty display name":    func(s *paasv1beta1.KVStoreSpec) { s.DisplayName = "" },
		"display name over 128": func(s *paasv1beta1.KVStoreSpec) { s.DisplayName = strings.Repeat("a", 129) },
		"upper case name":       func(s *paasv1beta1.KVStoreSpec) { s.Name = "Sessions" },
		"name over 40":          func(s *paasv1beta1.KVStoreSpec) { s.Name = strings.Repeat("a", 41) },
		"name ends with hyphen": func(s *paasv1beta1.KVStoreSpec) { s.Name = "sessions-" },
	}
	c := startCRDEnvtest(t)
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			require.Error(t, c.Create(context.Background(), newKVStore(mutate)))
		})
	}
}

func TestKVStoreCRD_nameIsImmutable(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	kv := newKVStore(nil)
	kv.Name = "kv-immutable1"
	require.NoError(t, c.Create(context.Background(), kv))

	// Act
	kv.Spec.Name = "renamed"
	err := c.Update(context.Background(), kv)

	// Assert
	require.Error(t, err)
	require.Contains(t, err.Error(), "name is immutable")
}

func TestKVStoreCRD_planAndEvictionPolicyCanChange(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	kv := newKVStore(nil)
	kv.Name = "kv-mutable123"
	require.NoError(t, c.Create(context.Background(), kv))

	// Act
	kv.Spec.Plan, kv.Spec.EvictionPolicy = paasv1beta1.KVPlanMedium, paasv1beta1.KVEvictionNoEviction

	// Assert
	require.NoError(t, c.Update(context.Background(), kv))
}
