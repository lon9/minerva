package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/application"
)

// Applications and Functions share one name space per Environment, so their reservation is
// the "workload" lease (ADR-0130 decision 8).

func workloadNameLease(holder string, createdAt time.Time) *coordinationv1.Lease {
	return &coordinationv1.Lease{
		Name: "name-workload-web", Namespace: testNS, CreationTimestamp: metav1.NewTime(createdAt),
		Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder},
	}
}

func listLeases(t *testing.T, c client.Client) []coordinationv1.Lease {
	t.Helper()
	var list coordinationv1.LeaseList
	require.NoError(t, c.List(context.Background(), &list))
	return list.Items
}

func TestService_CreateApplication_ReservesTheNameWithALeaseOwnedByTheApplication(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))

	// Act
	app, err := newService(c, newDirectory()).CreateApplication(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	leases := listLeases(t, c)
	require.Len(t, leases, 1)
	require.Equal(t, "name-workload-web", leases[0].Name)
	require.Equal(t, app.Name, *leases[0].Spec.HolderIdentity)
	require.Len(t, leases[0].OwnerReferences, 1)
	require.Equal(t, app.Name, leases[0].OwnerReferences[0].Name)
}

func TestService_CreateApplication_RejectsANameReservedByACreateStillInFlightWithoutTouchingTheQuota(t *testing.T) {
	// Arrange: a Function request reserved the name a moment ago and has not created its Function yet.
	c := newClient(t, readyEnvironment(testProject), workloadNameLease("fn-bbbbbbbbbb", time.Now()))
	quota := &fakeQuota{}

	// Act
	_, err := newQuotaService(c, quota).CreateApplication(context.Background(), createInput())

	// Assert
	require.ErrorIs(t, err, application.ErrNameTaken)
	require.Empty(t, quota.calls, "the name is settled before any unit is reserved")
	var apps paasv1beta1.ApplicationList
	require.NoError(t, c.List(context.Background(), &apps))
	require.Empty(t, apps.Items)
}

func TestService_CreateApplication_TakesOverAReservationItsCreatorAbandoned(t *testing.T) {
	// Arrange: a creator died long ago between reserving the name and creating its workload.
	c := newClient(t, readyEnvironment(testProject), workloadNameLease("fn-bbbbbbbbbb", time.Now().Add(-time.Hour)))

	// Act
	app, err := newService(c, newDirectory()).CreateApplication(context.Background(), createInput())

	// Assert
	require.NoError(t, err)
	leases := listLeases(t, c)
	require.Len(t, leases, 1)
	require.Equal(t, app.Name, *leases[0].Spec.HolderIdentity)
}

func TestService_CreateApplication_ReleasesTheNameAndReturnsTheUnitWhenTheCreateFails(t *testing.T) {
	// Arrange
	c := interceptedClient(t, interceptor.Funcs{Create: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		if _, ok := obj.(*paasv1beta1.Application); ok {
			return apierrors.NewInternalError(errors.New("etcd unavailable"))
		}
		return cl.Create(ctx, obj, opts...)
	}}, readyEnvironment(testProject))
	quota := &fakeQuota{}

	// Act
	_, err := newQuotaService(c, quota).CreateApplication(context.Background(), createInput())

	// Assert
	require.Error(t, err)
	require.Empty(t, listLeases(t, c), "a failed create must not keep the name")
	require.Zero(t, quota.net())
}

func TestService_CreateApplication_ReleasesTheNameWhenTheQuotaIsRefused(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	quota := &fakeQuota{failPositive: errors.New("quota exceeded")}

	// Act
	_, err := newQuotaService(c, quota).CreateApplication(context.Background(), createInput())

	// Assert
	require.Error(t, err)
	require.Empty(t, listLeases(t, c))
}
