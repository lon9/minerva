// Package admission holds cluster admission policies for tenant workloads and
// a test that runs them against a real kube-apiserver (envtest, no Docker).
package admission

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

const (
	policyFile     = "require-gvisor-runtimeclass.yaml"
	gvisorClass    = "gvisor"
	otherClass     = "runc-like"
	tenantNS       = "env-abc"
	platformNS     = "kube-system-like"
	admissionPause = 30 * time.Second
)

func startCluster(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run `make test-admission`")
	}
	env := &envtest.Environment{}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	return c
}

func applyPolicy(t *testing.T, c client.Client) {
	t.Helper()
	applyPolicyFile(t, c, policyFile)
}

// renderPolicy returns the policy as the workload-rbac chart renders it, the way a
// workload cluster receives it (OPS-05): the suites test what Helm installs.
func renderPolicy(t *testing.T, policyFile string) io.Reader {
	t.Helper()
	chart := filepath.Join("..", "..", "helm", "workload-rbac")
	out, err := exec.Command("helm", "template", "workload-rbac", chart,
		"--show-only", "templates/admission-"+policyFile).Output()
	require.NoError(t, err, "helm template %s", policyFile)
	return bytes.NewReader(out)
}

func applyPolicyFile(t *testing.T, c client.Client, policyFile string) {
	t.Helper()
	dec := yaml.NewYAMLOrJSONDecoder(renderPolicy(t, policyFile), 4096)
	for {
		var raw map[string]any
		if err := dec.Decode(&raw); err != nil {
			break
		}
		if len(raw) == 0 {
			continue
		}
		switch raw["kind"] {
		case "ValidatingAdmissionPolicy":
			obj := &admissionregistrationv1.ValidatingAdmissionPolicy{}
			require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(raw, obj))
			require.NoError(t, c.Create(context.Background(), obj))
		case "ValidatingAdmissionPolicyBinding":
			obj := &admissionregistrationv1.ValidatingAdmissionPolicyBinding{}
			require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(raw, obj))
			require.NoError(t, c.Create(context.Background(), obj))
		default:
			t.Fatalf("unexpected kind %v in %s", raw["kind"], policyFile)
		}
	}
}

func testPod(name, ns string, class *string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		Spec: corev1.PodSpec{
			RuntimeClassName: class,
			Containers:       []corev1.Container{{Name: "app", Image: "example.invalid/app:1"}},
		},
	}
}

func setup(t *testing.T) client.Client {
	t.Helper()
	c := startCluster(t)
	ctx := context.Background()
	for _, name := range []string{gvisorClass, otherClass} {
		require.NoError(t, c.Create(ctx, &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: name}, Handler: name}))
	}
	for _, ns := range []string{tenantNS, platformNS} {
		require.NoError(t, c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}))
	}
	applyPolicy(t, c)
	return c
}

// createEventually retries while the freshly created policy is still being
// type-checked and enforced by the apiserver.
func createEventually(t *testing.T, c client.Client, mk func(i int) *corev1.Pod, wantErr bool) error {
	t.Helper()
	var err error
	deadline := time.Now().Add(admissionPause)
	for i := 0; time.Now().Before(deadline); i++ {
		err = c.Create(context.Background(), mk(i))
		if (err != nil) == wantErr {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
	return err
}

func TestPolicy_RejectsNonGVisorRuntimeClassInTenantNamespace(t *testing.T) {
	c := setup(t)
	other := otherClass

	err := createEventually(t, c, func(i int) *corev1.Pod {
		return testPod("bad-"+string(rune('a'+i)), tenantNS, &other)
	}, true)

	require.Error(t, err)
	require.Contains(t, err.Error(), "gvisor")
}

func TestPolicy_RejectsMissingRuntimeClassInTenantNamespace(t *testing.T) {
	c := setup(t)

	err := createEventually(t, c, func(i int) *corev1.Pod {
		return testPod("none-"+string(rune('a'+i)), tenantNS, nil)
	}, true)

	require.Error(t, err)
}

func TestPolicy_AllowsGVisorRuntimeClassInTenantNamespace(t *testing.T) {
	c := setup(t)
	g := gvisorClass
	// Wait until the policy is enforcing, then check a gVisor Pod passes.
	other := otherClass
	require.Error(t, createEventually(t, c, func(i int) *corev1.Pod {
		return testPod("probe-"+string(rune('a'+i)), tenantNS, &other)
	}, true))

	require.NoError(t, c.Create(context.Background(), testPod("ok", tenantNS, &g)))
}

func TestPolicy_IgnoresNamespacesOutsideTenantPrefix(t *testing.T) {
	c := setup(t)
	other := otherClass
	probe := otherClass
	require.Error(t, createEventually(t, c, func(i int) *corev1.Pod {
		return testPod("probe-"+string(rune('a'+i)), tenantNS, &probe)
	}, true))

	require.NoError(t, c.Create(context.Background(), testPod("platform", platformNS, &other)))
}

// databasePod is what CloudNativePG creates: inheritedMetadata carries the
// workload-kind label, and no runtimeClassName can be set on a Cluster
// (ADR-0116 Decision 7).
func databasePod(name, kind string) *corev1.Pod {
	pod := testPod(name, tenantNS, nil)
	pod.Labels = map[string]string{"paas.dev/workload-kind": kind}
	return pod
}

func TestPolicy_AllowsDatabasePodsWithoutRuntimeClass(t *testing.T) {
	c := setup(t)
	other := otherClass
	require.Error(t, createEventually(t, c, func(i int) *corev1.Pod {
		return testPod("probe-"+string(rune('a'+i)), tenantNS, &other)
	}, true))

	err := c.Create(context.Background(), databasePod("db-1-1", "database"))

	require.NoError(t, err)
}

func TestPolicy_StillRejectsOtherWorkloadKindsWithoutRuntimeClass(t *testing.T) {
	c := setup(t)

	err := createEventually(t, c, func(i int) *corev1.Pod {
		return databasePod("app-"+string(rune('a'+i)), "application")
	}, true)

	require.Error(t, err)
	require.Contains(t, err.Error(), "gvisor")
}
