package admission

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

const (
	buildTriggerPolicyFile = "restrict-build-trigger.yaml"
	webhookUser            = "system:serviceaccount:paas-system:application-webhook"
	buildAdminUser         = "system:serviceaccount:paas-system:build-admin"
	buildNS                = "env-build"
)

var buildGVK = schema.GroupVersionKind{Group: "paas.dev", Version: "v1beta1", Kind: "Build"}

func startBuildCluster(t *testing.T) *rest.Config {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run `make test-admission`")
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{"../../../config/crd/bases"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	return cfg
}

// clientAs returns a client whose requests the apiserver attributes to user.
// system:masters keeps RBAC out of the way; the policy under test sees the
// impersonated username in request.userInfo.
func clientAs(t *testing.T, cfg *rest.Config, user string) client.Client {
	t.Helper()
	impersonated := rest.CopyConfig(cfg)
	impersonated.Impersonate = rest.ImpersonationConfig{UserName: user, Groups: []string{"system:masters"}}
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	c, err := client.New(impersonated, client.Options{Scheme: scheme})
	require.NoError(t, err)
	return c
}

func testBuild(name string, annotations map[string]string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"applicationRef": "app",
			"destination":    map[string]any{"repository": "web"},
			"source":         map[string]any{"type": "Image", "existingImage": "example.invalid/app:1"},
		},
	}}
	u.SetGroupVersionKind(buildGVK)
	u.SetName(name)
	u.SetNamespace(buildNS)
	u.SetAnnotations(annotations)
	return u
}

func setupBuildPolicy(t *testing.T) *rest.Config {
	t.Helper()
	cfg := startBuildCluster(t)
	admin := clientAs(t, cfg, "admin")
	require.NoError(t, admin.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: buildNS}}))
	applyPolicyFile(t, admin, buildTriggerPolicyFile)
	return cfg
}

// waitEnforcing blocks until the freshly created policy denies a probe Build.
func waitEnforcing(t *testing.T, c client.Client) {
	t.Helper()
	deadline := time.Now().Add(admissionPause)
	for i := 0; time.Now().Before(deadline); i++ {
		probe := testBuild("probe-"+string(rune('a'+i)), map[string]string{"paas.dev/trigger": "webhook"})
		if err := c.Create(context.Background(), probe); err != nil {
			require.True(t, apierrors.IsForbidden(err) || apierrors.IsInvalid(err), "unexpected error: %v", err)
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("policy never started enforcing")
}

func TestBuildTriggerPolicy_RejectsWebhookTriggerFromOtherPrincipals(t *testing.T) {
	cfg := setupBuildPolicy(t)
	tenant := clientAs(t, cfg, buildAdminUser)
	waitEnforcing(t, tenant)

	err := tenant.Create(context.Background(), testBuild("forged", map[string]string{"paas.dev/trigger": "webhook"}))

	require.Error(t, err)
	require.Contains(t, err.Error(), "application-webhook")
}

func TestBuildTriggerPolicy_AllowsWebhookTriggerFromWebhookServiceAccount(t *testing.T) {
	cfg := setupBuildPolicy(t)
	waitEnforcing(t, clientAs(t, cfg, buildAdminUser))

	err := clientAs(t, cfg, webhookUser).Create(context.Background(), testBuild("pushed", map[string]string{"paas.dev/trigger": "webhook"}))

	require.NoError(t, err)
}

func TestBuildTriggerPolicy_AllowsBuildsWithoutWebhookTrigger(t *testing.T) {
	cfg := setupBuildPolicy(t)
	tenant := clientAs(t, cfg, buildAdminUser)
	waitEnforcing(t, tenant)

	require.NoError(t, tenant.Create(context.Background(), testBuild("manual", nil)))
	require.NoError(t, tenant.Create(context.Background(), testBuild("other-trigger", map[string]string{"paas.dev/trigger": "manual"})))
}

func TestBuildTriggerPolicy_RejectsAddingWebhookTriggerToExistingBuild(t *testing.T) {
	cfg := setupBuildPolicy(t)
	tenant := clientAs(t, cfg, buildAdminUser)
	waitEnforcing(t, tenant)
	require.NoError(t, tenant.Create(context.Background(), testBuild("plain", nil)))

	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(buildGVK)
	require.NoError(t, tenant.Get(context.Background(), client.ObjectKey{Namespace: buildNS, Name: "plain"}, existing))
	existing.SetAnnotations(map[string]string{"paas.dev/trigger": "webhook"})
	err := tenant.Update(context.Background(), existing)

	require.Error(t, err)
}

func TestBuildTriggerPolicy_AllowsOtherAnnotationUpdatesOnWebhookBuild(t *testing.T) {
	cfg := setupBuildPolicy(t)
	waitEnforcing(t, clientAs(t, cfg, buildAdminUser))
	require.NoError(t, clientAs(t, cfg, webhookUser).Create(context.Background(), testBuild("pushed", map[string]string{"paas.dev/trigger": "webhook"})))

	// build-controller stamps paas.dev/auto-release after releasing the Build.
	controller := clientAs(t, cfg, "system:serviceaccount:paas-system:build-controller")
	existing := &unstructured.Unstructured{}
	existing.SetGroupVersionKind(buildGVK)
	require.NoError(t, controller.Get(context.Background(), client.ObjectKey{Namespace: buildNS, Name: "pushed"}, existing))
	existing.SetAnnotations(map[string]string{"paas.dev/trigger": "webhook", "paas.dev/auto-release": "r1"})

	require.NoError(t, controller.Update(context.Background(), existing))
}
