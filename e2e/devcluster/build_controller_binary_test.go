package devcluster

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	// A small public multi-stage Dockerfile build: Build Pods can reach the
	// internet but not the host, so an in-test git server is out of reach.
	// Override with MINERVA_BUILD_GIT_URL / MINERVA_BUILD_GIT_REF.
	defaultBuildGitURL = "https://github.com/traefik/whoami.git"
	defaultBuildGitRef = "master"
	realBuildTimeout   = 15 * time.Minute
)

// controllerKubeconfig writes a kubeconfig that authenticates with cfg's bearer
// token, so the build-controller binary runs under the ServiceAccount's rights.
func controllerKubeconfig(t *testing.T, cfg *rest.Config) string {
	t.Helper()
	kc := clientcmdapi.NewConfig()
	kc.Clusters["dev"] = &clientcmdapi.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	kc.AuthInfos["sa"] = &clientcmdapi.AuthInfo{Token: cfg.BearerToken}
	kc.Contexts["dev"] = &clientcmdapi.Context{Cluster: "dev", AuthInfo: "sa"}
	kc.CurrentContext = "dev"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, clientcmd.WriteToFile(*kc, path))
	return path
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// startBuildControllerBinary compiles cmd/build-controller and runs it as a
// subprocess against the dev cluster, the way it runs in a workload cluster.
// The returned buffer holds its log for failure messages.
func (c *cluster) startBuildControllerBinary(ctx context.Context, t *testing.T, registryHost string) *bytes.Buffer {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "build-controller")
	out, err := exec.Command("go", "build", "-o", bin, "../../cmd/build-controller").CombinedOutput()
	require.NoError(t, err, string(out))

	cfg := c.serviceAccountConfig(ctx, t, buildControllerSA, "build")
	logs := &bytes.Buffer{}
	cmd := exec.CommandContext(ctx, bin)
	cmd.Stdout, cmd.Stderr = logs, logs
	cmd.Env = append(os.Environ(),
		"KUBECONFIG="+controllerKubeconfig(t, cfg),
		"BUILD_CONTROLLER_REGISTRY_HOST="+registryHost,
		"BUILD_CONTROLLER_BUILDKIT_IMAGE=moby/buildkit:v0.35.2-rootless",
		"BUILD_CONTROLLER_BUILDPACKS_IMAGE=paketobuildpacks/builder-jammy-base:latest",
		"BUILD_CONTROLLER_BUILDPACKS_RUN_IMAGE=index.docker.io/paketobuildpacks/run-jammy-base:latest",
		"BUILD_CONTROLLER_GIT_IMAGE=alpine/git:v2.56.1",
		"BUILD_CONTROLLER_PUSH_IMAGE=gcr.io/go-containerregistry/crane:debug",
		"BUILD_CONTROLLER_TIMEOUT_DEFAULT=12m",
		"BUILD_CONTROLLER_TIMEOUT_MAX=14m",
		"BUILD_CONTROLLER_METRICS_ADDR=127.0.0.1:0",
	)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return logs
}

// TestBuildControllerBinary_RunsARealGitBuildThroughToTheRegistry runs the
// actual cmd/build-controller binary (BuildReconciler and AutoReleaseReconciler
// wiring, config loading, the ServiceAccount's RBAC) against the dev cluster and
// checks that a git Build becomes a real gVisor Build Pod whose image is pushed
// to the registry and recorded by digest.
func TestBuildControllerBinary_RunsARealGitBuildThroughToTheRegistry(t *testing.T) {
	if testing.Short() {
		t.Skip("real image build; skipped with -short")
	}
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), realBuildTimeout+2*time.Minute)
	defer cancel()

	// Arrange
	svc, err := c.typed.CoreV1().Services("registry").Get(ctx, "registry", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		// zot (token auth, a release of `make dev-stack-up`) replaced the plain-HTTP dev registry
		// this test pushes to without credentials; nothing installs that one any more.
		t.Skipf("the plain-HTTP dev registry (registry/registry) is not installed: %v", err)
	}
	require.NoError(t, err)
	registryHost := svc.Spec.ClusterIP + ":5000"
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	c.allowEgressToDevRegistry(ctx, t, namespace)
	logs := c.startBuildControllerBinary(ctx, t, registryHost)
	b := &paasv1beta1.Build{
		Name: workloadid.New(workloadid.Build), Namespace: namespace,
		Labels: map[string]string{paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID},
		Spec: paasv1beta1.BuildSpec{
			Destination: paasv1beta1.BuildDestination{Repository: "whoami"},
			Source: paasv1beta1.BuildSource{
				Type: paasv1beta1.BuildSourceGit,
				Git: &paasv1beta1.GitSource{
					URL: envOr("MINERVA_BUILD_GIT_URL", defaultBuildGitURL),
					Ref: envOr("MINERVA_BUILD_GIT_REF", defaultBuildGitRef),
				},
			},
			Builder: paasv1beta1.BuilderBuildKit,
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, b))
	t.Cleanup(func() { c.removeBuild(b) })
	t.Cleanup(func() { // runs before the Namespace goes away
		if t.Failed() {
			t.Logf("Build Pod logs:\n%s", c.buildPodLogs(namespace))
		}
	})

	// Act
	var got paasv1beta1.Build
	require.Eventually(t, func() bool {
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(b), &got); err != nil {
			return false
		}
		return got.Status.Phase == paasv1beta1.BuildPhaseSucceeded || got.Status.Phase == paasv1beta1.BuildPhaseFailed
	}, realBuildTimeout, 5*time.Second, "Build never finished; controller log:\n%s", logs.String())

	// Assert
	require.Equal(t, paasv1beta1.BuildPhaseSucceeded, got.Status.Phase, "status %+v\ncontroller log:\n%s", got.Status, logs.String())
	want := regexp.MustCompile("^" + regexp.QuoteMeta(registryHost+"/"+projectID+"/whoami") + "@sha256:[0-9a-f]{64}$")
	require.Regexp(t, want, got.Status.ImageRef)
	require.NotEmpty(t, got.Status.ResolvedCommit, "the cloned commit is recorded (ADR-0084)")
	digest := got.Status.ImageRef[len(got.Status.ImageRef)-len("sha256:")-64:]
	manifest, err := c.typed.CoreV1().RESTClient().Get().
		AbsPath("/api/v1/namespaces/registry/services/http:registry:5000/proxy/v2/"+projectID+"/whoami/manifests/"+digest).
		SetHeader("Accept", "application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json").
		DoRaw(ctx)
	require.NoError(t, err, "the registry has no manifest for the recorded digest")
	require.Contains(t, string(manifest), "schemaVersion")
}

// removeBuild drops a Build the controller may still hold a finalizer on, so
// the Environment's Namespace is not left Terminating.
func (c *cluster) removeBuild(b *paasv1beta1.Build) {
	bg := context.Background()
	var left paasv1beta1.Build
	if err := c.ctrl.Get(bg, client.ObjectKeyFromObject(b), &left); err != nil {
		return
	}
	left.Finalizers = nil
	_ = c.ctrl.Update(bg, &left)
	_ = c.ctrl.Delete(bg, &left)
}

// buildPodLogs returns every container's log of the Namespace's Pods, for
// diagnosing a failed Build step after the fact.
func (c *cluster) buildPodLogs(namespace string) string {
	bg := context.Background()
	pods, err := c.typed.CoreV1().Pods(namespace).List(bg, metav1.ListOptions{})
	if err != nil {
		return err.Error()
	}
	var sb strings.Builder
	for _, p := range pods.Items {
		names := []string{}
		for _, ic := range p.Spec.InitContainers {
			names = append(names, ic.Name)
		}
		for _, cn := range p.Spec.Containers {
			names = append(names, cn.Name)
		}
		for _, n := range names {
			raw, err := c.typed.CoreV1().Pods(namespace).GetLogs(p.Name, &corev1.PodLogOptions{Container: n, TailLines: new(int64(20))}).DoRaw(bg)
			fmt.Fprintf(&sb, "--- %s/%s (err=%v)\n%s\n", p.Name, n, err, raw)
		}
	}
	return sb.String()
}

// allowEgressToDevRegistry lets the Namespace's Build Pods push to the dev
// registry. In production the registry host sits outside the cluster's deny
// ranges and is reached through the internet rule; the dev registry is a
// ClusterIP Service, which the Environment's NetworkPolicies deny like any other
// in-cluster address (ADR-0081). NetworkPolicies add up, so this only opens the
// registry's own port for the test's Namespace.
func (c *cluster) allowEgressToDevRegistry(ctx context.Context, t *testing.T, namespace string) {
	t.Helper()
	tcp, port := corev1.ProtocolTCP, intstr.FromInt32(5000)
	policy := &networkingv1.NetworkPolicy{
		Name: "allow-egress-dev-registry", Namespace: namespace,
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress},
			Egress: []networkingv1.NetworkPolicyEgressRule{{
				To: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "registry"}},
					PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "registry"}},
				}},
				Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcp, Port: &port}},
			}},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, policy))
}
