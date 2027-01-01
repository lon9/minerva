package ctrlcache

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func routeOf(name string) *paasv1beta1.WorkloadRoute {
	return &paasv1beta1.WorkloadRoute{Kind: "Service", Name: name, Port: 80}
}

func TestRouteOnlyApplication_keepsTheRouteAndDropsTheRest(t *testing.T) {
	// Arrange
	obj, by, err := RouteOnlyApplication()()
	require.NoError(t, err)
	require.IsType(t, &paasv1beta1.Application{}, obj)
	app := &paasv1beta1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: "ns", ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "x"}}},
		Spec:       paasv1beta1.ApplicationSpec{DisplayName: "d"},
		Status: paasv1beta1.ApplicationStatus{
			Hostname: "h", ReadyReplicas: 3, Route: routeOf("svc"),
			Conditions: []metav1.Condition{{Type: "Ready"}},
		},
	}

	// Act
	out, err := by.Transform(app)

	// Assert
	require.NoError(t, err)
	got := out.(*paasv1beta1.Application)
	require.Equal(t, "a", got.Name)
	require.Empty(t, got.ManagedFields)
	require.Equal(t, routeOf("svc"), got.Status.Route)
	require.Equal(t, paasv1beta1.ApplicationSpec{}, got.Spec)
	require.Empty(t, got.Status.Hostname)
	require.Empty(t, got.Status.Conditions)
	require.Zero(t, got.Status.ReadyReplicas)
}

func TestRouteOnlyFunction_keepsTheRouteAndDropsTheRest(t *testing.T) {
	obj, by, err := RouteOnlyFunction()()
	require.NoError(t, err)
	require.IsType(t, &paasv1beta1.Function{}, obj)
	fn := &paasv1beta1.Function{
		ObjectMeta: metav1.ObjectMeta{Name: "f", ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "x"}}},
		Status:     paasv1beta1.FunctionStatus{Hostname: "h", Route: routeOf("svc")},
	}

	out, err := by.Transform(fn)

	require.NoError(t, err)
	got := out.(*paasv1beta1.Function)
	require.Empty(t, got.ManagedFields)
	require.Equal(t, routeOf("svc"), got.Status.Route)
	require.Empty(t, got.Status.Hostname)
}

func TestRouteOnly_passesThroughTombstones(t *testing.T) {
	_, by, err := RouteOnlyApplication()()
	require.NoError(t, err)
	tomb := "not-an-object"

	out, err := by.Transform(tomb)

	require.NoError(t, err)
	require.Equal(t, tomb, out)
}
