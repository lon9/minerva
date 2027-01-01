package storage_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/lon9/minerva/services/storage"
)

const lockNamespace = "storage"

func leaseClient(t *testing.T) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, coordinationv1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).Build()
}

// rulesBackend replaces the whole rule list on every write, as S3 does, and leaves a gap
// between reading and writing.
type rulesBackend struct {
	mu    sync.Mutex
	rules []string
}

func (b *rulesBackend) EnsureBucket(context.Context, string) error     { return nil }
func (b *rulesBackend) EnableVersioning(context.Context, string) error { return nil }

func (b *rulesBackend) ExpirePrefix(_ context.Context, _, prefix string, _ int32) error {
	b.mu.Lock()
	current := slices.Clone(b.rules)
	b.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rules = append(current, prefix)
	return nil
}

func TestSystemBucketService_ExpirePrefixKeepsTheRulesOfConcurrentReplicas(t *testing.T) {
	kube, backend := leaseClient(t), &rulesBackend{}
	replica := func() *storage.SystemBucketService {
		return storage.NewSystemBucketService(backend, nil,
			storage.WithBucketLocker(storage.NewLeaseLocker(kube, lockNamespace)))
	}
	replicas := []*storage.SystemBucketService{replica(), replica()}

	var wg sync.WaitGroup
	for i, prefix := range []string{"db-1/", "db-2/"} {
		wg.Go(func() {
			assert.NoError(t, replicas[i].ExpirePrefix(context.Background(), "database", "backups", prefix, 7))
		})
	}
	wg.Wait()

	assert.ElementsMatch(t, []string{"db-1/", "db-2/"}, backend.rules)
}

func TestLeaseLocker_releaseLetsTheNextHolderIn(t *testing.T) {
	locker := storage.NewLeaseLocker(leaseClient(t), lockNamespace)
	release, err := locker.Lock(context.Background(), "sys-database-backups")
	require.NoError(t, err)
	release(context.Background())

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	release, err = locker.Lock(ctx, "sys-database-backups")

	require.NoError(t, err)
	release(context.Background())
}

func TestLeaseLocker_givesUpWhenTheContextEndsWhileHeld(t *testing.T) {
	locker := storage.NewLeaseLocker(leaseClient(t), lockNamespace)
	release, err := locker.Lock(context.Background(), "sys-database-backups")
	require.NoError(t, err)
	defer release(context.Background())

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err = locker.Lock(ctx, "sys-database-backups")

	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestLeaseLocker_takesOverTheLeaseOfADeadHolder(t *testing.T) {
	kube := leaseClient(t)
	holder, seconds := "gone", int32(30)
	renewed := metav1.NewMicroTime(time.Now().Add(-time.Hour))
	require.NoError(t, kube.Create(context.Background(), &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Namespace: lockNamespace, Name: "lifecycle-sys-database-backups"},
		Spec:       coordinationv1.LeaseSpec{HolderIdentity: &holder, LeaseDurationSeconds: &seconds, RenewTime: &renewed},
	}))

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	release, err := storage.NewLeaseLocker(kube, lockNamespace).Lock(ctx, "sys-database-backups")

	require.NoError(t, err)
	release(context.Background())
}
