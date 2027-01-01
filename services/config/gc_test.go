package config_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/services/config"
)

var gcNow = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)

const gcGrace = 30 * time.Minute

// revisionWithSecret is an existing revision whose Secret is also in the store.
func revisionWithSecret(store *fakeSecretStore, configName string, revision int32) *paasv1beta1.ConfigRevision {
	rev := existingRevision(configName, revision)
	rev.Spec.SecretName = paasv1beta1.ConfigSecretName(configName, revision)
	ref := config.SecretRef{Namespace: testNS, Name: rev.Spec.SecretName}
	store.secrets[ref] = map[string]string{"K": "v"}
	store.createdAt[ref] = gcNow.Add(-24 * time.Hour)
	return rev
}

func releasePinning(name, configRef string) *paasv1beta1.Release {
	return &paasv1beta1.Release{
		Name: name, Namespace: testNS,
		Spec: paasv1beta1.ReleaseSpec{ApplicationRef: "app", BuildRef: "b", ConfigRef: configRef},
	}
}

func newCollector(c client.Client, store config.SecretStore) *config.GarbageCollector {
	return config.NewGarbageCollector(c, store, config.GCOptions{
		KeepPerConfig: 3, OrphanGrace: gcGrace, Now: func() time.Time { return gcNow },
	})
}

func revisionExists(t *testing.T, c client.Client, configName string, revision int32) bool {
	t.Helper()
	var rev paasv1beta1.ConfigRevision
	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: paasv1beta1.ConfigRevisionName(configName, revision)}, &rev)
	if err != nil {
		require.Error(t, err)
		return false
	}
	return true
}

func TestGarbageCollector_KeepsTheNewestRevisionsOfEachConfigAndDeletesOlderUnreferencedOnes(t *testing.T) {
	// Arrange
	store := newSecretStore()
	var objs []client.Object
	for rev := int32(1); rev <= 5; rev++ {
		objs = append(objs, revisionWithSecret(store, "web", rev))
	}
	c := newClient(t, objs...)

	// Act
	res, err := newCollector(c, store).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.False(t, revisionExists(t, c, "web", 1))
	require.False(t, revisionExists(t, c, "web", 2))
	for _, kept := range []int32{3, 4, 5} {
		require.True(t, revisionExists(t, c, "web", kept), "revision %d is within the newest 3", kept)
	}
	require.Len(t, res.DeletedRevisions, 2)
	require.NotContains(t, store.secrets, config.SecretRef{Namespace: testNS, Name: "cfg-web-1"})
	require.NotContains(t, store.secrets, config.SecretRef{Namespace: testNS, Name: "cfg-web-2"})
	require.Contains(t, store.secrets, config.SecretRef{Namespace: testNS, Name: "cfg-web-3"})
}

func TestGarbageCollector_NeverDeletesARevisionAReleasePins(t *testing.T) {
	// Arrange: revision 1 is far outside the newest 3 but a Release (e.g. a rollback target) pins it.
	store := newSecretStore()
	var objs []client.Object
	for rev := int32(1); rev <= 5; rev++ {
		objs = append(objs, revisionWithSecret(store, "web", rev))
	}
	objs = append(objs, releasePinning("r-old", paasv1beta1.ConfigRevisionName("web", 1)))
	c := newClient(t, objs...)

	// Act
	res, err := newCollector(c, store).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.True(t, revisionExists(t, c, "web", 1), "a pinned revision must survive")
	require.Contains(t, store.secrets, config.SecretRef{Namespace: testNS, Name: "cfg-web-1"})
	require.False(t, revisionExists(t, c, "web", 2))
	require.Len(t, res.DeletedRevisions, 1)
}

func TestGarbageCollector_AReleaseInAnotherNamespaceDoesNotPinTheRevision(t *testing.T) {
	// Arrange: the other namespace's Release names the same revision.
	store := newSecretStore()
	var objs []client.Object
	for rev := int32(1); rev <= 4; rev++ {
		objs = append(objs, revisionWithSecret(store, "web", rev))
	}
	other := releasePinning("r-other", paasv1beta1.ConfigRevisionName("web", 1))
	other.Namespace = "env-other"
	objs = append(objs, other)
	c := newClient(t, objs...)

	// Act
	_, err := newCollector(c, store).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.False(t, revisionExists(t, c, "web", 1))
}

func TestGarbageCollector_CountsEachConfigSeparately(t *testing.T) {
	// Arrange
	store := newSecretStore()
	var objs []client.Object
	for rev := int32(1); rev <= 4; rev++ {
		objs = append(objs, revisionWithSecret(store, "web", rev))
	}
	for rev := int32(1); rev <= 2; rev++ {
		objs = append(objs, revisionWithSecret(store, "worker", rev))
	}
	c := newClient(t, objs...)

	// Act
	_, err := newCollector(c, store).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.False(t, revisionExists(t, c, "web", 1))
	require.True(t, revisionExists(t, c, "worker", 1), "worker has fewer than 3 revisions")
	require.True(t, revisionExists(t, c, "worker", 2))
}

func TestGarbageCollector_DeletesOrphanSecretsOnlyAfterTheGracePeriod(t *testing.T) {
	// Arrange: no ConfigRevision references either Secret (crash between Secret and CRD create).
	store := newSecretStore()
	stale := config.SecretRef{Namespace: testNS, Name: "cfg-web-9"}
	fresh := config.SecretRef{Namespace: testNS, Name: "cfg-web-10"}
	store.secrets[stale], store.createdAt[stale] = map[string]string{"K": "v"}, gcNow.Add(-gcGrace-time.Minute)
	store.secrets[fresh], store.createdAt[fresh] = map[string]string{"K": "v"}, gcNow.Add(-time.Minute)
	c := newClient(t, readyEnvironment(testProject))

	// Act
	res, err := newCollector(c, store).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.NotContains(t, store.secrets, stale)
	require.Contains(t, store.secrets, fresh, "a young Secret may belong to a Create still in flight")
	require.Equal(t, []config.SecretRef{stale}, res.DeletedOrphanSecrets)
}

// config-admin may list Secrets only in an Environment Namespace (IMP-14), so the sweep lists them one
// Environment at a time and never asks for a Namespace that is not one.
func TestGarbageCollector_ListsSecretsOnlyInEnvironmentNamespaces(t *testing.T) {
	// Arrange: an Environment with no ConfigRevision at all still has its orphan collected.
	store := newSecretStore()
	stale := config.SecretRef{Namespace: testNS, Name: "cfg-web-9"}
	elsewhere := config.SecretRef{Namespace: "kube-system", Name: "cfg-web-1"}
	store.secrets[stale], store.createdAt[stale] = map[string]string{"K": "v"}, gcNow.Add(-gcGrace-time.Minute)
	store.secrets[elsewhere], store.createdAt[elsewhere] = map[string]string{"K": "v"}, gcNow.Add(-24*time.Hour)
	c := newClient(t, readyEnvironment(testProject))

	// Act
	res, err := newCollector(c, store).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{testNS}, store.listed)
	require.Equal(t, []config.SecretRef{stale}, res.DeletedOrphanSecrets)
	require.Contains(t, store.secrets, elsewhere)
}

func TestGarbageCollector_KeepsASecretReferencedByARevision(t *testing.T) {
	// Arrange: the Secret is old but its revision exists.
	store := newSecretStore()
	c := newClient(t, revisionWithSecret(store, "web", 1))

	// Act
	res, err := newCollector(c, store).Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.Contains(t, store.secrets, config.SecretRef{Namespace: testNS, Name: "cfg-web-1"})
	require.Empty(t, res.DeletedOrphanSecrets)
}

func TestGarbageCollector_ContinuesPastAFailureAndReportsIt(t *testing.T) {
	// Arrange: deleting revision 1's Secret fails; revision 2 is still collectable.
	store := newSecretStore()
	var objs []client.Object
	for rev := int32(1); rev <= 5; rev++ {
		objs = append(objs, revisionWithSecret(store, "web", rev))
	}
	boom := errors.New("boom")
	store.deleteErrFor = map[config.SecretRef]error{{Namespace: testNS, Name: "cfg-web-1"}: boom}
	c := newClient(t, objs...)

	// Act
	res, err := newCollector(c, store).Collect(context.Background())

	// Assert
	require.ErrorIs(t, err, boom)
	require.True(t, revisionExists(t, c, "web", 1), "a revision whose Secret could not be deleted keeps its CRD so a retry can finish")
	require.False(t, revisionExists(t, c, "web", 2))
	require.Len(t, res.DeletedRevisions, 1)
}

func TestGarbageCollector_DefaultsToTenRevisionsPerConfig(t *testing.T) {
	// Arrange
	store := newSecretStore()
	var objs []client.Object
	for rev := int32(1); rev <= 12; rev++ {
		objs = append(objs, existingRevision("web", rev))
	}
	c := newClient(t, objs...)
	collector := config.NewGarbageCollector(c, store, config.GCOptions{})

	// Act
	res, err := collector.Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.Len(t, res.DeletedRevisions, 2)
	require.False(t, revisionExists(t, c, "web", 2))
	require.True(t, revisionExists(t, c, "web", 3))
}

func TestGarbageCollector_LeavesSecretsItDoesNotManageAlone(t *testing.T) {
	// Arrange: the SecretStore lists only what config-admin wrote, so a tenant's
	// own K8s Secret in the same namespace is invisible to the sweep.
	c := newClient(t, &corev1.Secret{Name: "tenant-secret", Namespace: testNS})
	collector := newCollector(c, config.NewK8sSecretStore(c))

	// Act
	_, err := collector.Collect(context.Background())

	// Assert
	require.NoError(t, err)
	var got corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "tenant-secret"}, &got))
}

// fakeClusters serves a fixed client per cluster ID, as kubeclient.Registry does.
type fakeClusters map[string]client.Client

func (f fakeClusters) Client(id string) (client.Client, error) {
	c, ok := f[id]
	if !ok {
		return nil, errors.New("unknown cluster " + id)
	}
	return c, nil
}

func (f fakeClusters) ClusterIDs() []string {
	ids := make([]string, 0, len(f))
	for id := range f {
		ids = append(ids, id)
	}
	return ids
}

func collectorOverClusters(clusters fakeClusters, store config.SecretStore, ids ...string) *config.GarbageCollector {
	return config.NewGarbageCollector(kubeclient.NewRouted(clusters), store, config.GCOptions{
		KeepPerConfig: 3, OrphanGrace: gcGrace, Now: func() time.Time { return gcNow }, Clusters: kubeclient.StaticClusters(ids...),
	})
}

func TestGarbageCollector_SweepsEveryWorkloadCluster(t *testing.T) {
	// Arrange: each cluster holds one config with revisions beyond the keep limit.
	store := newSecretStore()
	var objsA, objsB []client.Object
	for rev := int32(1); rev <= 5; rev++ {
		objsA = append(objsA, revisionWithSecret(store, "web", rev))
		objsB = append(objsB, revisionWithSecret(store, "worker", rev))
	}
	a, b := newClient(t, objsA...), newClient(t, objsB...)

	// Act
	res, err := collectorOverClusters(fakeClusters{"a": a, "b": b}, store, "a", "b").Collect(context.Background())

	// Assert
	require.NoError(t, err)
	require.Len(t, res.DeletedRevisions, 4, "two old revisions from each cluster")
	require.False(t, revisionExists(t, a, "web", 1))
	require.False(t, revisionExists(t, b, "worker", 1))
	require.True(t, revisionExists(t, a, "web", 5))
	require.True(t, revisionExists(t, b, "worker", 5))
}

func TestGarbageCollector_AnUnreachableClusterDoesNotStopTheSweepOfTheOthers(t *testing.T) {
	// Arrange: cluster "down" is not served, so it errors; "a" must still be swept.
	store := newSecretStore()
	var objs []client.Object
	for rev := int32(1); rev <= 5; rev++ {
		objs = append(objs, revisionWithSecret(store, "web", rev))
	}
	a := newClient(t, objs...)

	// Act
	res, err := collectorOverClusters(fakeClusters{"a": a}, store, "down", "a").Collect(context.Background())

	// Assert
	require.Error(t, err, "the failure must be reported")
	require.Contains(t, err.Error(), "down")
	require.Len(t, res.DeletedRevisions, 2)
	require.False(t, revisionExists(t, a, "web", 1))
}

// hangingClient blocks every List until its context ends, like an unreachable cluster.
type hangingClient struct{ client.Client }

func (hangingClient) List(ctx context.Context, _ client.ObjectList, _ ...client.ListOption) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestGarbageCollector_AHangingClusterTimesOutWithoutBlockingTheOthers(t *testing.T) {
	// Arrange
	store := newSecretStore()
	var objs []client.Object
	for rev := int32(1); rev <= 5; rev++ {
		objs = append(objs, revisionWithSecret(store, "web", rev))
	}
	a := newClient(t, objs...)
	collector := config.NewGarbageCollector(
		kubeclient.NewRouted(fakeClusters{"a": a, "hang": hangingClient{a}}), store,
		config.GCOptions{KeepPerConfig: 3, OrphanGrace: gcGrace, Now: func() time.Time { return gcNow },
			Clusters: kubeclient.StaticClusters("hang", "a"), ClusterTimeout: 100 * time.Millisecond})

	// Act
	start := time.Now()
	res, err := collector.Collect(context.Background())

	// Assert
	require.Less(t, time.Since(start), 5*time.Second)
	require.Error(t, err)
	require.Contains(t, err.Error(), "hang")
	require.Len(t, res.DeletedRevisions, 2)
}
