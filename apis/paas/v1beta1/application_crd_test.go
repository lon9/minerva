package v1beta1_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// startCRDEnvtest boots a real kube-apiserver with the generated CRDs so the
// schema's validation rules are exercised by the real admission path. It skips
// when KUBEBUILDER_ASSETS is unset; run via `make test-crds`.
func startCRDEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run `make test-crds`")
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{"../../../config/crd/bases"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	return c
}

func newApplication(scaling *paasv1beta1.ScalingPolicy) *paasv1beta1.Application {
	return &paasv1beta1.Application{
		Name: "app-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.ApplicationSpec{DisplayName: "web", Name: "web", Scaling: scaling},
	}
}

func TestApplicationCRD_acceptsValidScalingPolicy(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(&paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3, Metric: paasv1beta1.ScalingMetricCPU, TargetUtilization: 70})

	require.NoError(t, c.Create(context.Background(), app))
}

func TestApplicationCRD_rejectsMinReplicasAboveMaxReplicas(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(&paasv1beta1.ScalingPolicy{MinReplicas: 5, MaxReplicas: 2})

	err := c.Create(context.Background(), app)

	require.ErrorContains(t, err, "minReplicas must not exceed maxReplicas")
}

func TestApplicationCRD_rejectsUnknownScalingMetric(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(&paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 2, Metric: "custom"})

	err := c.Create(context.Background(), app)

	require.Error(t, err)
}

func TestApplicationCRD_rejectsEmptyDisplayName(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Spec.DisplayName = ""

	err := c.Create(context.Background(), app)

	require.Error(t, err)
}

func TestApplicationCRD_acceptsValidName(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Spec.Name = "my-app-1"

	require.NoError(t, c.Create(context.Background(), app))
}

func TestApplicationCRD_rejectsInvalidName(t *testing.T) {
	cases := map[string]string{
		"starts with digit":  "1app",
		"uppercase":          "MyApp",
		"trailing hyphen":    "app-",
		"underscore":         "my_app",
		"over 40 characters": "a" + strings.Repeat("b", 40),
	}
	for caseName, name := range cases {
		t.Run(caseName, func(t *testing.T) {
			c := startCRDEnvtest(t)
			app := newApplication(nil)
			app.Spec.Name = name

			err := c.Create(context.Background(), app)

			require.Error(t, err)
		})
	}
}

func TestApplicationCRD_rejectsNameChange(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Spec.Name = "my-app"
	require.NoError(t, c.Create(context.Background(), app))

	app.Spec.Name = "other-app"
	err := c.Update(context.Background(), app)

	require.ErrorContains(t, err, "name is immutable")
}

func TestApplicationCRD_rejectsNameRemoval(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Spec.Name = "my-app"
	require.NoError(t, c.Create(context.Background(), app))

	app.Spec.Name = ""
	err := c.Update(context.Background(), app)

	require.ErrorContains(t, err, "name is immutable")
}

func TestApplicationCRD_allowsUpdatingOtherFieldsWhenNameUnchanged(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Spec.Name = "my-app"
	require.NoError(t, c.Create(context.Background(), app))

	app.Spec.DisplayName = "renamed"

	require.NoError(t, c.Update(context.Background(), app))
}

func TestApplicationCRD_kindDefaultsToWeb(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-kinddefaul"

	// Act
	require.NoError(t, c.Create(context.Background(), app))

	// Assert
	var got paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(app), &got))
	require.Equal(t, paasv1beta1.ApplicationKindWeb, got.Spec.Kind)
}

func TestApplicationCRD_rejectsUnknownKind(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-kindunknow"
	app.Spec.Kind = "cron"

	err := c.Create(context.Background(), app)

	require.Error(t, err)
}

func TestApplicationCRD_kindIsImmutable(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-kindimmuta"
	app.Spec.Kind = paasv1beta1.ApplicationKindWorker
	require.NoError(t, c.Create(context.Background(), app))

	// Act
	app.Spec.Kind = paasv1beta1.ApplicationKindWeb
	err := c.Update(context.Background(), app)

	// Assert
	require.ErrorContains(t, err, "kind is immutable")
}

func TestApplicationCRD_requiresNameOnWorker(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-workername"
	app.Spec.Kind = paasv1beta1.ApplicationKindWorker
	app.Spec.Name = ""

	// Act
	err := c.Create(context.Background(), app)

	// Assert
	require.Error(t, err)
}

func TestApplicationCRD_acceptsNameOnWorker(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-workername"
	app.Spec.Kind = paasv1beta1.ApplicationKindWorker
	app.Spec.Name = "queue"

	require.NoError(t, c.Create(context.Background(), app))
}

func TestApplicationCRD_accessAuthDefaultsToIAM(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-accessdefau"
	app.Spec.Access = &paasv1beta1.ApplicationAccess{}

	// Act
	require.NoError(t, c.Create(context.Background(), app))

	// Assert
	var got paasv1beta1.Application
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(app), &got))
	require.Equal(t, paasv1beta1.ApplicationAuthIAM, got.Spec.Access.Auth)
}

func TestApplicationCRD_acceptsPublicAccessAuth(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-accesspubli"
	app.Spec.Access = &paasv1beta1.ApplicationAccess{Auth: paasv1beta1.ApplicationAuthPublic}

	require.NoError(t, c.Create(context.Background(), app))
}

func TestApplicationCRD_rejectsUnknownAccessAuth(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-accessunkno"
	app.Spec.Access = &paasv1beta1.ApplicationAccess{Auth: "BASIC"}

	err := c.Create(context.Background(), app)

	require.Error(t, err)
}

func TestApplicationCRD_rejectsAccessOnWorker(t *testing.T) {
	c := startCRDEnvtest(t)
	app := newApplication(nil)
	app.Name = "app-workeraccess"
	app.Spec.Kind = paasv1beta1.ApplicationKindWorker
	app.Spec.Access = &paasv1beta1.ApplicationAccess{Auth: paasv1beta1.ApplicationAuthPublic}

	err := c.Create(context.Background(), app)

	require.ErrorContains(t, err, "a worker is not exposed")
}
