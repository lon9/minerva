package function_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/function"
)

// Functions and Applications share one name space per Environment, so their reservation is the
// "workload" lease (ADR-0130 decision 8): a reservation taken by an Application blocks a Function.

func workloadLease(holder string, createdAt time.Time) *coordinationv1.Lease {
	return &coordinationv1.Lease{
		Name: "name-workload-thumbs", Namespace: testNS, CreationTimestamp: metav1.NewTime(createdAt),
		Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder},
	}
}

func listLeases(t *testing.T, c client.Client) []coordinationv1.Lease {
	t.Helper()
	var list coordinationv1.LeaseList
	require.NoError(t, c.List(context.Background(), &list))
	return list.Items
}

func failingFunctionCreate(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*paasv1beta1.Function); ok {
				return apierrors.NewInternalError(errors.New("etcd unavailable"))
			}
			return cl.Create(ctx, obj, opts...)
		}}).Build()
}

func TestService_CreateFunction_ReservesTheNameWithALeaseOwnedByTheFunction(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	fn, err := newService(c).CreateFunction(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	leases := listLeases(t, c)
	require.Len(t, leases, 1)
	require.Equal(t, "name-workload-thumbs", leases[0].Name)
	require.Equal(t, fn.Name, *leases[0].Spec.HolderIdentity)
	require.Len(t, leases[0].OwnerReferences, 1)
	require.Equal(t, fn.Name, leases[0].OwnerReferences[0].Name)
}

func TestService_CreateFunction_RejectsANameReservedByAnApplicationCreateStillInFlight(t *testing.T) {
	// Arrange: an Application request reserved the name a moment ago and has not created it yet.
	c := newClient(t, readyEnvironment(testProject), workloadLease("app-bbbbbbbbbb", time.Now()))
	quota := &fakeQuota{}

	// Act
	_, err := newService(c, function.WithQuota(quota)).CreateFunction(context.Background(), createInput())

	// Assert
	require.ErrorIs(t, err, function.ErrNameTaken)
	require.Empty(t, quota.deltas, "the name is settled before any unit is reserved")
}

func TestService_CreateFunction_TakesOverAReservationItsCreatorAbandoned(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), workloadLease("app-bbbbbbbbbb", time.Now().Add(-time.Hour)))

	// Act
	fn, err := newService(c).CreateFunction(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	leases := listLeases(t, c)
	require.Len(t, leases, 1)
	require.Equal(t, fn.Name, *leases[0].Spec.HolderIdentity)
}

func TestService_CreateFunction_ReleasesTheNameAndReturnsTheUnitWhenTheCreateFails(t *testing.T) {
	// Arrange
	c := failingFunctionCreate(t, readyEnvironment(testProject))
	quota := &fakeQuota{}

	// Act
	_, err := newService(c, function.WithQuota(quota)).CreateFunction(context.Background(), createInput())

	// Assert
	require.Error(t, err)
	require.Empty(t, listLeases(t, c), "a failed create must not keep the name")
	require.Len(t, quota.deltas, 2)
	require.Equal(t, 0, quota.deltas[0]+quota.deltas[1])
}

func TestService_CreateFunction_ReleasesTheNameWhenTheQuotaIsRefused(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	quota := &fakeQuota{reserveErr: errors.New("quota exceeded")}

	// Act
	_, err := newService(c, function.WithQuota(quota)).CreateFunction(context.Background(), createInput())

	// Assert
	require.Error(t, err)
	require.Empty(t, listLeases(t, c))
}
