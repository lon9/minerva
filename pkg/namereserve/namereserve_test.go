package namereserve_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/lon9/minerva/pkg/namereserve"
)

const (
	testNamespace = "env-1"
	testScope     = "job"
	testName      = "nightly"
)

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func holderExists(exists bool) namereserve.HolderExists {
	return func(context.Context, string) (bool, error) { return exists, nil }
}

func leaseKey(scope, name string) types.NamespacedName {
	return types.NamespacedName{Namespace: testNamespace, Name: "name-" + scope + "-" + name}
}

func leaseHeldBy(holder string, createdAt time.Time) *coordinationv1.Lease {
	key := leaseKey(testScope, testName)
	return &coordinationv1.Lease{
		Name: key.Name, Namespace: key.Namespace, CreationTimestamp: metav1.NewTime(createdAt),
		Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder},
	}
}

func TestReserve_RecordsTheHolderInALeaseNamedAfterScopeAndName(t *testing.T) {
	// Arrange
	c := newClient(t)

	// Act
	_, err := namereserve.Reserve(context.Background(), c, testNamespace, testScope, testName, "job-a", holderExists(false))

	// Assert
	require.NoError(t, err)
	var lease coordinationv1.Lease
	require.NoError(t, c.Get(context.Background(), leaseKey(testScope, testName), &lease))
	require.NotNil(t, lease.Spec.HolderIdentity)
	require.Equal(t, "job-a", *lease.Spec.HolderIdentity)
}

func TestReserve_ReportsTakenWhileTheHolderObjectExists(t *testing.T) {
	// Arrange
	c := newClient(t, leaseHeldBy("job-a", time.Now().Add(-time.Hour)))

	// Act
	_, err := namereserve.Reserve(context.Background(), c, testNamespace, testScope, testName, "job-b", holderExists(true))

	// Assert
	require.ErrorIs(t, err, namereserve.ErrTaken)
}

func TestReserve_ReportsTakenWhileTheHolderIsStillBeingCreated(t *testing.T) {
	// Arrange: the lease is seconds old and its object is not there yet, as between the
	// reservation and the Create of the object.
	c := newClient(t, leaseHeldBy("job-a", time.Now()))

	// Act
	_, err := namereserve.Reserve(context.Background(), c, testNamespace, testScope, testName, "job-b", holderExists(false))

	// Assert
	require.ErrorIs(t, err, namereserve.ErrTaken)
}

func TestReserve_ReclaimsALeaseWhoseHolderNeverAppeared(t *testing.T) {
	// Arrange: a creator died after reserving and before creating its object.
	c := newClient(t, leaseHeldBy("job-a", time.Now().Add(-time.Hour)))

	// Act
	_, err := namereserve.Reserve(context.Background(), c, testNamespace, testScope, testName, "job-b", holderExists(false))

	// Assert
	require.NoError(t, err)
	var lease coordinationv1.Lease
	require.NoError(t, c.Get(context.Background(), leaseKey(testScope, testName), &lease))
	require.Equal(t, "job-b", *lease.Spec.HolderIdentity)
}

func TestReserve_ReturnsTheLookupErrorInsteadOfGuessing(t *testing.T) {
	// Arrange
	c := newClient(t, leaseHeldBy("job-a", time.Now().Add(-time.Hour)))
	boom := errors.New("apiserver unavailable")

	// Act
	_, err := namereserve.Reserve(context.Background(), c, testNamespace, testScope, testName, "job-b",
		func(context.Context, string) (bool, error) { return false, boom })

	// Assert
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, namereserve.ErrTaken)
}

func TestReserve_KeepsScopesAndNamespacesApart(t *testing.T) {
	// Arrange
	c := newClient(t, leaseHeldBy("job-a", time.Now()))

	// Act
	_, otherScope := namereserve.Reserve(context.Background(), c, testNamespace, "database", testName, "db-a", holderExists(false))
	_, otherNamespace := namereserve.Reserve(context.Background(), c, "env-2", testScope, testName, "job-b", holderExists(false))

	// Assert
	require.NoError(t, otherScope)
	require.NoError(t, otherNamespace)
}

func TestReserve_ExactlyOneConcurrentCallerWins(t *testing.T) {
	// Arrange
	c := newClient(t)
	const racers = 16
	errs := make([]error, racers)
	var wg sync.WaitGroup
	start := make(chan struct{})

	// Act
	for i := range errs {
		wg.Go(func() {
			<-start
			_, errs[i] = namereserve.Reserve(context.Background(), c, testNamespace, testScope, testName, "job-"+string(rune('a'+i)), holderExists(true))
		})
	}
	close(start)
	wg.Wait()

	// Assert
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, namereserve.ErrTaken):
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, won)
}

func TestReservation_ReleaseFreesTheNameAndIsIdempotent(t *testing.T) {
	// Arrange
	c := newClient(t)
	res, err := namereserve.Reserve(context.Background(), c, testNamespace, testScope, testName, "job-a", holderExists(false))
	require.NoError(t, err)

	// Act
	first := res.Release(context.Background())
	second := res.Release(context.Background())

	// Assert
	require.NoError(t, first)
	require.NoError(t, second)
	err = c.Get(context.Background(), leaseKey(testScope, testName), &coordinationv1.Lease{})
	require.True(t, apierrors.IsNotFound(err))
}

func TestReservation_AttachMakesTheObjectTheOwnerSoItsDeletionFreesTheName(t *testing.T) {
	// Arrange
	owner := &corev1.ConfigMap{Name: "job-a", Namespace: testNamespace, UID: "uid-1"}
	c := newClient(t, owner)
	res, err := namereserve.Reserve(context.Background(), c, testNamespace, testScope, testName, "job-a", holderExists(false))
	require.NoError(t, err)

	// Act
	err = res.Attach(context.Background(), owner)

	// Assert
	require.NoError(t, err)
	var lease coordinationv1.Lease
	require.NoError(t, c.Get(context.Background(), leaseKey(testScope, testName), &lease))
	require.Len(t, lease.OwnerReferences, 1)
	require.Equal(t, "job-a", lease.OwnerReferences[0].Name)
	require.Equal(t, types.UID("uid-1"), lease.OwnerReferences[0].UID)
}
