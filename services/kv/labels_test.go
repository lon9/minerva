package kv_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/managedlabel"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/services/kv"
)

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func TestCreateKVStore_StoresTheManagedByLabelBesideTheInternalLabels(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))
	in := createInput("cache", paasv1beta1.KVPlanNano)
	in.Labels = managedByStackA

	got, err := newService(t, c).CreateKVStore(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, "stack-a", got.Labels[managedlabel.Key])
	require.Equal(t, testProject, got.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, got.Name, got.Labels[paasv1beta1.LabelKVID])
}

func TestCreateKVStore_RejectsAnyOtherLabelKeyAndCreatesNothing(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))
	in := createInput("cache", paasv1beta1.KVPlanNano)
	in.Labels = map[string]string{"team": "x"}

	_, err := newService(t, c).CreateKVStore(context.Background(), in)

	require.ErrorIs(t, err, kv.ErrInvalidArgument)
	var list paasv1beta1.KVStoreList
	require.NoError(t, c.List(context.Background(), &list))
	require.Empty(t, list.Items)
}

func TestUpdateKVStore_SetsLabelsAndKeepsTheSpecAndInternalLabels(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))

	updated, err := updateKVStore(t, newService(t, c), context.Background(),
		maskUpdate(kvID(1), &kvv1.KVStore{Labels: managedByStackA}, "labels"))

	require.NoError(t, err)
	require.Equal(t, "stack-a", updated.Labels[managedlabel.Key])
	stored := getKV(t, c, kvID(1))
	require.Equal(t, "stack-a", stored.Labels[managedlabel.Key])
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, paasv1beta1.KVPlanSmall, stored.Spec.Plan, "the spec is untouched")
}

func TestUpdateKVStore_AnEmptyLabelsMaskRemovesTheManagedByLabelOnly(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache", func(k *paasv1beta1.KVStore) {
		k.Labels[managedlabel.Key] = "stack-a"
	}))

	_, err := updateKVStore(t, newService(t, c), context.Background(), maskUpdate(kvID(1), &kvv1.KVStore{}, "labels"))

	require.NoError(t, err)
	stored := getKV(t, c, kvID(1))
	require.NotContains(t, stored.Labels, managedlabel.Key)
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
}

func TestUpdateKVStore_AMaskWithoutLabelsKeepsTheManagedByLabel(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache", func(k *paasv1beta1.KVStore) {
		k.Labels[managedlabel.Key] = "stack-a"
	}))

	_, err := updateKVStore(t, newService(t, c), context.Background(),
		maskUpdate(kvID(1), &kvv1.KVStore{DisplayName: "primary"}, "display_name"))

	require.NoError(t, err)
	require.Equal(t, "stack-a", getKV(t, c, kvID(1)).Labels[managedlabel.Key])
}

func TestUpdateKVStore_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))

	_, err := updateKVStore(t, newService(t, c), context.Background(),
		maskUpdate(kvID(1), &kvv1.KVStore{Labels: map[string]string{"team": "x"}}, "labels"))

	require.ErrorIs(t, err, kv.ErrInvalidArgument)
	require.NotContains(t, getKV(t, c, kvID(1)).Labels, "team")
}

func TestServer_ExposesOnlyTheManagedByLabelAndForwardsCreateLabels(t *testing.T) {
	stored := existingKV(1, "cache", func(k *paasv1beta1.KVStore) {
		k.Labels[managedlabel.Key] = "stack-a"
	})
	ops := &fakeOps{kv: stored}
	s := kv.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	got, err := s.GetKVStore(connecttest.WithRequest(t, context.Background(), withCaller(&kvv1.GetKVStoreRequest{ProjectId: testProject})))
	require.NoError(t, err)
	require.Equal(t, managedByStackA, got.GetLabels())

	_, err = s.CreateKVStore(connecttest.WithRequest(t, context.Background(), withCaller(&kvv1.CreateKVStoreRequest{
		ProjectId: testProject, Name: "cache", Plan: kvv1.KVPlan_KV_PLAN_NANO, Labels: managedByStackA,
	})))
	require.NoError(t, err)
	require.Equal(t, managedByStackA, ops.got.Labels)
}
