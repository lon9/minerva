package hostalloc_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/hostalloc"
)

const testNS = "env-one"

func sha6(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:6]
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func application(name, namespace, slug, hostnameLabel string) *paasv1beta1.Application {
	labels := map[string]string{}
	if hostnameLabel != "" {
		labels[paasv1beta1.LabelHostname] = hostnameLabel
	}
	return &paasv1beta1.Application{
		Name: name, Namespace: namespace, Labels: labels,
		Spec: paasv1beta1.ApplicationSpec{Name: slug},
	}
}

func function(name, namespace, slug, hostnameLabel string) *paasv1beta1.Function {
	labels := map[string]string{}
	if hostnameLabel != "" {
		labels[paasv1beta1.LabelHostname] = hostnameLabel
	}
	return &paasv1beta1.Function{
		Name: name, Namespace: namespace, Labels: labels,
		Spec: paasv1beta1.FunctionSpec{Name: slug},
	}
}

func TestLabel_JoinsSlugAndFirstSixHexOfIDHash(t *testing.T) {
	// Act
	label := hostalloc.Label("myapp", "fn-0123456789", 0)

	// Assert
	require.Equal(t, "myapp-"+sha6("fn-0123456789"), label)
}

func TestLabel_RetryAttemptChangesTheHash(t *testing.T) {
	// Act
	first := hostalloc.Label("myapp", "fn-0123456789", 0)
	second := hostalloc.Label("myapp", "fn-0123456789", 1)

	// Assert
	require.NotEqual(t, first, second)
	require.Equal(t, "myapp-"+sha6("fn-0123456789-1"), second)
}

func TestNameInUse(t *testing.T) {
	tests := map[string]struct {
		objs []client.Object
		slug string
		want bool
	}{
		"no workload":                      {slug: "api", want: false},
		"application with the slug":        {objs: []client.Object{application("app-1", testNS, "api", "")}, slug: "api", want: true},
		"function with the slug":           {objs: []client.Object{function("fn-1", testNS, "api", "")}, slug: "api", want: true},
		"other slug":                       {objs: []client.Object{function("fn-1", testNS, "web", "")}, slug: "api", want: false},
		"same slug in another environment": {objs: []client.Object{function("fn-1", "env-two", "api", "")}, slug: "api", want: false},
		"worker application has no slug":   {objs: []client.Object{application("app-1", testNS, "", "")}, slug: "api", want: false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, tt.objs...)

			// Act
			got, err := hostalloc.NameInUse(context.Background(), c, testNS, tt.slug)

			// Assert
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestPickLabel_ReturnsAttemptZeroWhenFree(t *testing.T) {
	// Arrange
	c := newClient(t)

	// Act
	label, err := hostalloc.PickLabel(context.Background(), c, "api", "fn-0123456789")

	// Assert
	require.NoError(t, err)
	require.Equal(t, hostalloc.Label("api", "fn-0123456789", 0), label)
}

func TestPickLabel_SkipsALabelHeldByAnotherKind(t *testing.T) {
	tests := map[string]func(label string) client.Object{
		"held by an application": func(label string) client.Object { return application("app-1", "env-two", "api", label) },
		"held by a function":     func(label string) client.Object { return function("fn-other", "env-two", "api", label) },
	}
	for name, holder := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, holder(hostalloc.Label("api", "fn-0123456789", 0)))

			// Act
			label, err := hostalloc.PickLabel(context.Background(), c, "api", "fn-0123456789")

			// Assert
			require.NoError(t, err)
			require.Equal(t, hostalloc.Label("api", "fn-0123456789", 1), label)
		})
	}
}

func TestPickLabel_FailsAfterTooManyCollisions(t *testing.T) {
	// Arrange: every candidate is held.
	var objs []client.Object
	for attempt := range hostalloc.MaxAttempts {
		objs = append(objs, function(fmt.Sprintf("fn-holder-%d", attempt), "env-two", "api", hostalloc.Label("api", "fn-0123456789", attempt)))
	}
	c := newClient(t, objs...)

	// Act
	_, err := hostalloc.PickLabel(context.Background(), c, "api", "fn-0123456789")

	// Assert
	require.Error(t, err)
}

func TestWorkloadExists_FindsAnApplicationOrAFunctionByObjectName(t *testing.T) {
	// Arrange
	c := newClient(t, application("app-one", testNS, "api", ""), function("fn-one", testNS, "web", ""))
	exists := hostalloc.WorkloadExists(c, testNS)

	// Act
	app, errApp := exists(context.Background(), "app-one")
	fn, errFn := exists(context.Background(), "fn-one")
	missing, errMissing := exists(context.Background(), "app-two")

	// Assert
	require.NoError(t, errApp)
	require.NoError(t, errFn)
	require.NoError(t, errMissing)
	require.True(t, app)
	require.True(t, fn)
	require.False(t, missing)
}

func TestWorkloadExists_DoesNotLookInAnotherNamespace(t *testing.T) {
	// Arrange
	c := newClient(t, application("app-one", "env-two", "api", ""))

	// Act
	found, err := hostalloc.WorkloadExists(c, testNS)(context.Background(), "app-one")

	// Assert
	require.NoError(t, err)
	require.False(t, found)
}
