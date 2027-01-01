package kv_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/kvsecret"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/services/kv"
)

func createInput(name string, plan paasv1beta1.KVPlan) kv.CreateInput {
	return kv.CreateInput{ProjectID: testProject, EnvironmentID: testEnvID, Name: name, Plan: plan}
}

func TestCreateKVStore_WritesTheKVStoreAndItsSecrets(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	s := newService(t, c)

	// Act
	got, err := s.CreateKVStore(context.Background(), createInput("cache", paasv1beta1.KVPlanNano))

	// Assert
	require.NoError(t, err)
	stored := getKV(t, c, got.Name)
	require.Equal(t, kvID(1), stored.Name)
	require.Equal(t, "cache", stored.Spec.DisplayName, "display name defaults to the name")
	require.Equal(t, paasv1beta1.KVEvictionAllKeysLRU, stored.Spec.EvictionPolicy)
	require.Equal(t, paasv1beta1.KVPersistenceNone, stored.Spec.Persistence)
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "cache", stored.Labels[paasv1beta1.LabelName])

	conn := getSecret(t, c, kvsecret.ConnSecretName(kvID(1)))
	server := getSecret(t, c, kvsecret.ServerSecretName(kvID(1)))
	require.True(t, kvsecret.Current(kvsecret.Store{ID: kvID(1), Name: "cache", Namespace: testNS}, conn.Data, server.Data),
		"the Secrets agree with each other and name the store")
	for _, secret := range []client.Object{conn, server} {
		owners := secret.GetOwnerReferences()
		require.Len(t, owners, 1, "the KVStore owns its Secrets, so deleting it collects them")
		require.Equal(t, kvID(1), owners[0].Name)
		require.Equal(t, kvID(1), secret.GetLabels()[paasv1beta1.LabelKVID])
	}
}

func TestCreateKVStore_RefusesBadInputWithoutWritingAnything(t *testing.T) {
	cases := map[string]kv.CreateInput{
		"no plan":         createInput("cache", ""),
		"unknown plan":    createInput("cache", "kv.huge"),
		"bad name":        createInput("Bad_Name", paasv1beta1.KVPlanNano),
		"bad eviction":    {ProjectID: testProject, EnvironmentID: testEnvID, Name: "cache", Plan: paasv1beta1.KVPlanNano, EvictionPolicy: "random"},
		"no project":      {EnvironmentID: testEnvID, Name: "cache", Plan: paasv1beta1.KVPlanNano},
		"malformed env":   {ProjectID: testProject, EnvironmentID: "Not_Valid", Name: "cache", Plan: paasv1beta1.KVPlanNano},
		"control chars":   {ProjectID: testProject, EnvironmentID: testEnvID, Name: "cache", DisplayName: "a\x00b", Plan: paasv1beta1.KVPlanNano},
		"display too big": {ProjectID: testProject, EnvironmentID: testEnvID, Name: "cache", DisplayName: string(make([]rune, 129)), Plan: paasv1beta1.KVPlanNano},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject))

			// Act
			_, err := newService(t, c).CreateKVStore(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, kv.ErrInvalidArgument)
			var list paasv1beta1.KVStoreList
			require.NoError(t, c.List(context.Background(), &list))
			require.Empty(t, list.Items)
		})
	}
}

func TestCreateKVStore_RefusesADuplicateNameInTheEnvironment(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingKV(9, "cache"))

	// Act
	_, err := newService(t, c).CreateKVStore(context.Background(), createInput("cache", paasv1beta1.KVPlanNano))

	// Assert
	require.ErrorIs(t, err, kv.ErrDuplicateName)
}

func TestCreateKVStore_ReservesQuotaWeightedByPlanAndReturnsItOnFailure(t *testing.T) {
	t.Run("reserves the plan's units", func(t *testing.T) {
		// Arrange
		q := &fakeQuota{}
		c := newClient(t, readyEnvironment(testProject))

		// Act
		_, err := newService(t, c, kv.WithQuota(q)).CreateKVStore(context.Background(), createInput("cache", paasv1beta1.KVPlanMedium))

		// Assert
		require.NoError(t, err)
		require.Equal(t, []int{16}, q.deltas)
	})
	t.Run("a refused reservation creates nothing", func(t *testing.T) {
		// Arrange
		q := &fakeQuota{reserveErr: kv.ErrQuotaExceeded}
		c := newClient(t, readyEnvironment(testProject))

		// Act
		_, err := newService(t, c, kv.WithQuota(q)).CreateKVStore(context.Background(), createInput("cache", paasv1beta1.KVPlanSmall))

		// Assert
		require.ErrorIs(t, err, kv.ErrQuotaExceeded)
		var list paasv1beta1.KVStoreList
		require.NoError(t, c.List(context.Background(), &list))
		require.Empty(t, list.Items)
		_, getErr := getSecretErr(c, kvsecret.ConnSecretName(kvID(1)))
		require.True(t, apierrors.IsNotFound(getErr), "no Secret is left behind")
	})
}

func TestCreateKVStore_EnforcesTheProjectLimits(t *testing.T) {
	t.Run("count", func(t *testing.T) {
		// Arrange
		c := newClient(t, readyEnvironment(testProject), existingKV(8, "a"), existingKV(9, "b"))

		// Act
		_, err := newService(t, c, kv.WithLimits(kv.Limits{MaxKVStores: 2, MaxTotalMaxmemoryMiB: 10000})).
			CreateKVStore(context.Background(), createInput("c", paasv1beta1.KVPlanNano))

		// Assert
		require.ErrorIs(t, err, kv.ErrLimitExceeded)
	})
	t.Run("total memory", func(t *testing.T) {
		// Arrange: one kv.small (256 MiB) is there; a kv.medium (1024) would make 1280 > 1000.
		c := newClient(t, readyEnvironment(testProject), existingKV(9, "a"))

		// Act
		_, err := newService(t, c, kv.WithLimits(kv.Limits{MaxKVStores: 10, MaxTotalMaxmemoryMiB: 1000})).
			CreateKVStore(context.Background(), createInput("b", paasv1beta1.KVPlanMedium))

		// Assert
		require.ErrorIs(t, err, kv.ErrLimitExceeded)
	})
}

func TestGetKVStore_HidesAnotherProjectsEnvironment(t *testing.T) {
	// Arrange: the Environment CRD belongs to a different project.
	c := newClient(t, readyEnvironment("other-project"), existingKV(1, "cache"))

	// Act
	_, err := newService(t, c).GetKVStore(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.ErrorIs(t, err, kv.ErrKVStoreNotFound)
}

func TestListKVStores_PagesInIdOrderAndFiltersByName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingKV(3, "c"), existingKV(1, "a"), existingKV(2, "b"))
	s := newService(t, c)

	// Act
	first, token, err := s.ListKVStores(context.Background(), testProject, testEnvID, "", 2, "")
	require.NoError(t, err)
	second, next, err := s.ListKVStores(context.Background(), testProject, testEnvID, "", 2, token)
	require.NoError(t, err)
	named, _, err := s.ListKVStores(context.Background(), testProject, testEnvID, "b", 0, "")
	require.NoError(t, err)

	// Assert
	require.Equal(t, []string{kvID(1), kvID(2)}, []string{first[0].Name, first[1].Name})
	require.NotEmpty(t, token)
	require.Equal(t, []string{kvID(3)}, []string{second[0].Name})
	require.Empty(t, next)
	require.Len(t, named, 1)
	require.Equal(t, kvID(2), named[0].Name)
}

func TestUpdateKVStore_ChangesOnlyTheMaskedFields(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))
	s := newService(t, c)
	res := &kvv1.KVStore{DisplayName: "  Session cache ", Plan: kvv1.KVPlan_KV_PLAN_NANO, EvictionPolicy: kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_NOEVICTION}

	// Act
	_, err := updateKVStore(t, s, context.Background(), maskUpdate(kvID(1), res, "display_name", "eviction_policy"))

	// Assert
	require.NoError(t, err)
	stored := getKV(t, c, kvID(1))
	require.Equal(t, "Session cache", stored.Spec.DisplayName)
	require.Equal(t, paasv1beta1.KVEvictionNoEviction, stored.Spec.EvictionPolicy)
	require.Equal(t, paasv1beta1.KVPlanSmall, stored.Spec.Plan, "plan was not in the mask")
}

func TestUpdateKVStore_PlanChangeAdjustsQuotaByTheDifference(t *testing.T) {
	cases := []struct {
		name  string
		plan  kvv1.KVPlan
		want  []int
		after paasv1beta1.KVPlan
	}{
		{"grow small to medium reserves 12", kvv1.KVPlan_KV_PLAN_MEDIUM, []int{12}, paasv1beta1.KVPlanMedium},
		{"shrink small to nano returns 3", kvv1.KVPlan_KV_PLAN_NANO, []int{-3}, paasv1beta1.KVPlanNano},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			q := &fakeQuota{}
			c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))

			// Act
			_, err := updateKVStore(t, newService(t, c, kv.WithQuota(q)), context.Background(), maskUpdate(kvID(1), &kvv1.KVStore{Plan: tc.plan}, "plan"))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, q.deltas)
			require.Equal(t, tc.after, getKV(t, c, kvID(1)).Spec.Plan)
		})
	}
}

func TestUpdateKVStore_RefusesGrowthPastTheProjectLimitButAllowsShrinking(t *testing.T) {
	limits := kv.WithLimits(kv.Limits{MaxKVStores: 10, MaxTotalMaxmemoryMiB: 300})
	t.Run("growth refused", func(t *testing.T) {
		// Arrange: small(256) -> medium(1024) is over 300.
		c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))

		// Act
		_, err := updateKVStore(t, newService(t, c, limits), context.Background(), maskUpdate(kvID(1), &kvv1.KVStore{Plan: kvv1.KVPlan_KV_PLAN_MEDIUM}, "plan"))

		// Assert
		require.ErrorIs(t, err, kv.ErrLimitExceeded)
		require.Equal(t, paasv1beta1.KVPlanSmall, getKV(t, c, kvID(1)).Spec.Plan)
	})
	t.Run("shrinking over a lowered limit is allowed", func(t *testing.T) {
		// Arrange: two smalls (512) are over the 300 limit already.
		c := newClient(t, readyEnvironment(testProject), existingKV(1, "a"), existingKV(2, "b"))

		// Act
		_, err := updateKVStore(t, newService(t, c, limits), context.Background(), maskUpdate(kvID(1), &kvv1.KVStore{Plan: kvv1.KVPlan_KV_PLAN_NANO}, "plan"))

		// Assert
		require.NoError(t, err)
	})
}

func TestUpdateKVStore_Refusals(t *testing.T) {
	cases := []struct {
		name string
		res  *kvv1.KVStore
		mask []string
		want error
	}{
		{"name is immutable", &kvv1.KVStore{Name: "other"}, []string{"name"}, fieldmask.ErrImmutable},
		{"suspended has its own RPCs", &kvv1.KVStore{Suspended: true}, []string{"suspended"}, kv.ErrInvalidArgument},
		{"empty display name", &kvv1.KVStore{DisplayName: " "}, []string{"display_name"}, kv.ErrInvalidArgument},
		{"unspecified plan", &kvv1.KVStore{}, []string{"plan"}, kv.ErrInvalidArgument},
		{"stale etag", &kvv1.KVStore{Etag: "stale", DisplayName: "x"}, []string{"display_name"}, etag.ErrMismatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))

			// Act
			_, err := updateKVStore(t, newService(t, c), context.Background(), maskUpdate(kvID(1), tc.res, tc.mask...))

			// Assert
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestStopAndStartKVStore_AreIdempotentAndToggleSuspended(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))
	s := newService(t, c)
	ctx := context.Background()

	// Act + Assert
	for range 2 {
		got, err := s.StopKVStore(ctx, testProject, testEnvID, kvID(1))
		require.NoError(t, err)
		require.True(t, got.Spec.Suspended)
	}
	require.True(t, getKV(t, c, kvID(1)).Spec.Suspended)
	for range 2 {
		got, err := s.StartKVStore(ctx, testProject, testEnvID, kvID(1))
		require.NoError(t, err)
		require.False(t, got.Spec.Suspended)
	}
	require.False(t, getKV(t, c, kvID(1)).Spec.Suspended)
}

func TestDeleteKVStore_DeletesTheCRDAndReturnsItsQuotaOnce(t *testing.T) {
	// Arrange
	q := &fakeQuota{}
	c := newClient(t, readyEnvironment(testProject), existingKV(1, "cache"))
	s := newService(t, c, kv.WithQuota(q))

	// Act
	err := s.DeleteKVStore(context.Background(), testProject, testEnvID, kvID(1))
	again := s.DeleteKVStore(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.NoError(t, err)
	require.ErrorIs(t, again, kv.ErrKVStoreNotFound)
	require.Equal(t, []int{-4}, q.deltas, "a kv.small is returned exactly once")
	var got paasv1beta1.KVStore
	require.True(t, apierrors.IsNotFound(c.Get(context.Background(), client.ObjectKey{Namespace: testNS, Name: kvID(1)}, &got)))
}

func TestMutationsRefuseAKVStoreThatIsBeingDeleted(t *testing.T) {
	// Arrange
	now := metav1Now()
	deleting := existingKV(1, "cache", func(k *paasv1beta1.KVStore) {
		k.DeletionTimestamp = &now
		k.Finalizers = []string{paasv1beta1.KVStoreFinalizer}
	})
	c := newClient(t, readyEnvironment(testProject), deleting)
	s := newService(t, c)

	// Act
	_, stopErr := s.StopKVStore(context.Background(), testProject, testEnvID, kvID(1))
	_, updErr := updateKVStore(t, s, context.Background(), maskUpdate(kvID(1), &kvv1.KVStore{DisplayName: "x"}, "display_name"))
	delErr := s.DeleteKVStore(context.Background(), testProject, testEnvID, kvID(1))

	// Assert
	require.ErrorIs(t, stopErr, kv.ErrKVStoreDeleting)
	require.ErrorIs(t, updErr, kv.ErrKVStoreDeleting)
	require.NoError(t, delErr, "deleting twice is not an error")
}
