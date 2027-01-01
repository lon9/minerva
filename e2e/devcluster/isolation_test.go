// Package devcluster holds checks that need the kind dev cluster
// (deploy/dev/cluster, ADR-0089): Cilium-enforced NetworkPolicy and gVisor.
// Unlike the rest of e2e/ it does not use testcontainers; when the cluster is
// not up the tests skip explicitly instead of failing.
package devcluster

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/remotecommand"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/orchestrator"
	"github.com/lon9/minerva/services/orchestrator/orchestratortest"
)

const (
	kubeconfigEnv    = "MINERVA_DEV_CLUSTER_KUBECONFIG"
	probeImage       = "busybox:1.37"
	probeTimeoutSecs = 3
	// Cilium evaluates policy on the Pod port after Service DNAT, so these are
	// the Traefik container ports: web (the gateway entryPoint tenants may call)
	// and traefik (stands in for any port the policy must not open).
	traefikGatewayPort = 8000
	traefikOtherPort   = 8080
	s3Port             = 8333
	httpdPort          = 8080
	metadataAddress    = "169.254.169.254"
	postgresPort       = 5432
	redisPort          = 6379
	// The dev cluster has no Postgres/Redis, so the platform datastores are
	// stood in for by listeners in a platform namespace.
	datastoreNamespace = "paas-system"
)

// devClusterConfig mirrors deploy/dev/cluster/up.sh's topology. The deny CIDRs
// are the kind Pod/Service/node ranges (ADR-0081 PLATFORM_EGRESS_DENY_CIDRS).
func devClusterConfig() orchestrator.Config {
	return orchestrator.Config{
		TraefikNamespace:         "traefik",
		EgressDenyCIDRs:          []string{"10.244.0.0/16", "10.96.0.0/16", "172.16.0.0/12"},
		StorageNamespace:         "paas-storage",
		StoragePodLabels:         map[string]string{"app.kubernetes.io/name": "seaweedfs-filer"},
		StoragePort:              s3Port,
		GatewayPort:              traefikGatewayPort,
		PodSecurityVersion:       "latest",
		DefaultQuota:             orchestrator.DefaultQuota(),
		WorkloadIdentityAudience: "minerva-workload-identity",
		AppsBaseDomain:           "apps.example.test",
		SecretReaders:            orchestratortest.SecretReaders(orchestrator.SecretReaderServices),
	}
}

type cluster struct {
	cfg    *rest.Config
	typed  kubernetes.Interface
	ctrl   client.Client
	config orchestrator.Config
}

func connectCluster(t *testing.T) *cluster {
	t.Helper()
	path := os.Getenv(kubeconfigEnv)
	if path == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		path = filepath.Join(home, ".local/state/minerva/dev-cluster/kubeconfig")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skipf("dev cluster kubeconfig %s not found; run `make dev-cluster-up` (or set %s)", path, kubeconfigEnv)
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", path)
	require.NoError(t, err)
	typed, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	if _, err := typed.Discovery().ServerVersion(); err != nil {
		t.Skipf("dev cluster not reachable: %v", err)
	}
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	return &cluster{cfg: cfg, typed: typed, ctrl: c, config: devClusterConfig()}
}

// requireNoInClusterController skips the test when the Helm stack (`make dev-stack-up`) runs the
// named controller in the cluster. The test drives its own in-process copy of that reconciler and
// asserts on objects the stack's copy would change at the same time ("the object has been modified"),
// so it only holds on the cluster `make dev-cluster-up` makes, where nothing reconciles on its own.
func (c *cluster) requireNoInClusterController(t *testing.T, namespace, name string) {
	t.Helper()
	d, err := c.typed.AppsV1().Deployments(namespace).Get(context.Background(), name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return
	}
	require.NoError(t, err)
	if d.Status.ReadyReplicas > 0 || (d.Spec.Replicas != nil && *d.Spec.Replicas > 0) {
		t.Skipf("%s/%s runs in the cluster (make dev-stack-up) and would reconcile the same objects as this test's own copy", namespace, name)
	}
}

// environment creates an Environment CR and runs the real EnvironmentReconciler
// on it, so the NetworkPolicies under test are exactly what production emits.
func (c *cluster) environment(ctx context.Context, t *testing.T) string {
	t.Helper()
	_, environmentID := c.environmentIDs(ctx, t)
	return paasv1beta1.NamespaceName(environmentID)
}

// environmentIDs is environment for tests that go through the services, which
// look the Environment up by the Namespace-derived name and check its project.
func (c *cluster) environmentIDs(ctx context.Context, t *testing.T) (projectID, environmentID string) {
	t.Helper()
	projectID, environmentID = uuid.New().String(), uuid.New().String()
	env := &paasv1beta1.Environment{
		Name: paasv1beta1.NamespaceName(environmentID),
		Spec: paasv1beta1.EnvironmentSpec{ProjectID: projectID, EnvironmentID: environmentID},
	}
	require.NoError(t, c.ctrl.Create(ctx, env))
	rec := &orchestrator.EnvironmentReconciler{Client: c.ctrl, Config: c.config}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(env)}
	t.Cleanup(func() {
		bg := context.Background()
		if err := c.ctrl.Delete(bg, env); err == nil {
			_, _ = rec.Reconcile(bg, req)
		}
	})
	// The orchestrator running in the dev stack reconciles the same Environment,
	// so the first write can lose an optimistic-lock race.
	require.Eventually(t, func() bool {
		_, err := rec.Reconcile(ctx, req)
		return err == nil
	}, 30*time.Second, 200*time.Millisecond, "reconcile Environment %s", env.Name)
	return projectID, environmentID
}

func restrictedPod(name string, command ...string) *corev1.Pod {
	runtimeClass := "gvisor"
	no, yes := false, true
	user := int64(65534)
	return &corev1.Pod{
		Name: name, Labels: map[string]string{"app": name},
		Spec: corev1.PodSpec{
			RuntimeClassName:             &runtimeClass,
			AutomountServiceAccountToken: &no,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot:   &yes,
				RunAsUser:      &user,
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name:    "c",
				Image:   probeImage,
				Command: command,
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: &no,
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
			}},
		},
	}
}

func (c *cluster) startPod(ctx context.Context, t *testing.T, ns string, pod *corev1.Pod) string {
	t.Helper()
	_, err := c.typed.CoreV1().Pods(ns).Create(ctx, pod, metav1.CreateOptions{})
	require.NoError(t, err)
	var ip string
	require.Eventually(t, func() bool {
		got, err := c.typed.CoreV1().Pods(ns).Get(ctx, pod.Name, metav1.GetOptions{})
		if err != nil || got.Status.Phase != corev1.PodRunning || got.Status.PodIP == "" {
			return false
		}
		ip = got.Status.PodIP
		return true
	}, 3*time.Minute, time.Second, "pod %s/%s did not reach Running", ns, pod.Name)
	return ip
}

// platformDatastoreStandIn starts a Pod in a platform namespace that really
// listens on the Postgres and Redis ports, and checks from a Pod in that same
// namespace that both are open, so a tenant's "closed" result is the policy and
// not a missing listener. It returns the stand-in's IP.
func (c *cluster) platformDatastoreStandIn(ctx context.Context, t *testing.T) string {
	t.Helper()
	server := restrictedPod("tenant-isolation-datastore", "sh", "-c", fmt.Sprintf(
		"(while true; do nc -l -p %d; done) & while true; do nc -l -p %d; done", postgresPort, redisPort))
	control := restrictedPod("tenant-isolation-datastore-control", "sleep", "3600")
	pods := c.typed.CoreV1().Pods(datastoreNamespace)
	for _, p := range []*corev1.Pod{server, control} {
		_ = pods.Delete(ctx, p.Name, metav1.DeleteOptions{})
		name := p.Name
		t.Cleanup(func() {
			_ = pods.Delete(context.Background(), name, metav1.DeleteOptions{})
		})
	}
	require.Eventually(t, func() bool {
		_, err := pods.Get(ctx, server.Name, metav1.GetOptions{})
		return err != nil
	}, time.Minute, time.Second, "previous stand-in Pod did not terminate")
	ip := c.startPod(ctx, t, datastoreNamespace, server)
	c.startPod(ctx, t, datastoreNamespace, control)
	for _, port := range []int{postgresPort, redisPort} {
		open, err := c.reachable(ctx, datastoreNamespace, control.Name, ip, port)
		require.NoError(t, err)
		require.True(t, open, "stand-in must listen on %d inside its own namespace", port)
	}
	return ip
}

func httpdServer(name string) *corev1.Pod {
	return restrictedPod(name, "sh", "-c",
		fmt.Sprintf("mkdir -p /tmp/www && echo ok > /tmp/www/index.html && httpd -f -p %d -h /tmp/www", httpdPort))
}

// exec runs sh -c script in the client Pod and reports whether it exited 0.
func (c *cluster) exec(ctx context.Context, ns, pod, script string) (bool, error) {
	req := c.typed.CoreV1().RESTClient().Post().Resource("pods").Namespace(ns).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: "c", Command: []string{"sh", "-c", script}, Stdout: true, Stderr: true,
		}, clientgoscheme.ParameterCodec)
	exe, err := remotecommand.NewSPDYExecutor(c.cfg, "POST", req.URL())
	if err != nil {
		return false, err
	}
	var out, errOut bytes.Buffer
	err = exe.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: &out, Stderr: &errOut})
	if err == nil {
		return true, nil
	}
	if strings.Contains(err.Error(), "exit code") {
		return false, nil
	}
	return false, fmt.Errorf("exec in %s/%s: %w (stderr: %s)", ns, pod, err, errOut.String())
}

func (c *cluster) reachable(ctx context.Context, ns, pod, host string, port int) (bool, error) {
	return c.exec(ctx, ns, pod, fmt.Sprintf("nc -z -w %d %s %d", probeTimeoutSecs, host, port))
}

func (c *cluster) nodeIPs(ctx context.Context) (control, worker string, err error) {
	nodes, err := c.typed.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", "", err
	}
	for _, n := range nodes.Items {
		for _, a := range n.Status.Addresses {
			if a.Type != corev1.NodeInternalIP {
				continue
			}
			if _, isControl := n.Labels["node-role.kubernetes.io/control-plane"]; isControl {
				control = a.Address
			} else if worker == "" {
				worker = a.Address
			}
		}
	}
	if control == "" || worker == "" {
		return "", "", fmt.Errorf("need a control-plane and a worker node, got %d nodes", len(nodes.Items))
	}
	return control, worker, nil
}

func (c *cluster) podIP(ctx context.Context, ns, labelSelector string) (string, error) {
	pods, err := c.typed.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	if err != nil {
		return "", err
	}
	if len(pods.Items) == 0 {
		return "", fmt.Errorf("no pod in %s matching %s", ns, labelSelector)
	}
	return pods.Items[0].Status.PodIP, nil
}

// TestTenantIsolation_RealClusterEnforcesEnvironmentNetworkPolicies is the
// post-deploy check of ADR-0081: from a gVisor tenant Pod, what the policies
// generated by the real EnvironmentReconciler must allow is reachable and
// everything else is not.
func TestTenantIsolation_RealClusterEnforcesEnvironmentNetworkPolicies(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	// Arrange
	nsA, nsB := c.environment(ctx, t), c.environment(ctx, t)
	c.startPod(ctx, t, nsA, restrictedPod("client", "sleep", "3600"))
	srvA := c.startPod(ctx, t, nsA, httpdServer("srv"))
	srvB := c.startPod(ctx, t, nsB, httpdServer("srv"))
	control, worker, err := c.nodeIPs(ctx)
	require.NoError(t, err)
	traefik, err := c.podIP(ctx, c.config.TraefikNamespace, "app.kubernetes.io/name=traefik")
	require.NoError(t, err)
	storage, err := c.podIP(ctx, c.config.StorageNamespace, "app.kubernetes.io/name=seaweedfs-filer")
	require.NoError(t, err)
	datastore := c.platformDatastoreStandIn(ctx, t)
	_, err = c.typed.CoreV1().Services(nsB).Create(ctx, &corev1.Service{
		Name: "srv",
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": "srv"},
			Ports:    []corev1.ServicePort{{Port: httpdPort}},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	probes := []struct {
		name string
		host string
		port int
		open bool
	}{
		{"same-namespace Pod", srvA, httpdPort, true},
		{"gateway entryPoint on Traefik", traefik, traefikGatewayPort, true},
		{"S3 (storage)", storage, s3Port, true},
		{"internet HTTPS", "1.1.1.1", 443, true},
		{"other Environment Pod by IP", srvB, httpdPort, false},
		{"other Environment Service by DNS", "srv." + nsB + ".svc.cluster.local", httpdPort, false},
		{"non-gateway Traefik port", traefik, traefikOtherPort, false},
		{"K8s API via Service IP", "10.96.0.1", 443, false},
		{"K8s API on control-plane node", control, 6443, false},
		{"kubelet on worker node", worker, 10250, false},
		{"cloud metadata address", metadataAddress, 80, false},
		{"platform Postgres stand-in", datastore, postgresPort, false},
		{"platform Redis stand-in", datastore, redisPort, false},
	}

	// Act + Assert
	dnsOK, err := c.exec(ctx, nsA, "client",
		fmt.Sprintf("nslookup -timeout=%d kubernetes.default.svc.cluster.local", probeTimeoutSecs))
	require.NoError(t, err)
	require.True(t, dnsOK, "DNS lookup through kube-dns must work")

	for _, p := range probes {
		t.Run(p.name, func(t *testing.T) {
			got, err := c.reachable(ctx, nsA, "client", p.host, p.port)
			require.NoError(t, err)
			require.Equal(t, p.open, got, "%s:%d reachable=%v, want %v", p.host, p.port, got, p.open)
		})
	}
}

// buildPod is a restrictedPod carrying the label that marks a Build Pod, which
// the Environment's NetworkPolicies keep out of same-Namespace traffic.
func buildPod(pod *corev1.Pod) *corev1.Pod {
	pod.Labels[paasv1beta1.LabelBuildID] = pod.Name
	return pod
}

func TestTenantIsolation_RealClusterKeepsBuildPodsOutOfSameNamespaceTraffic(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	// Arrange
	ns := c.environment(ctx, t)
	c.startPod(ctx, t, ns, restrictedPod("client", "sleep", "3600"))
	srv := c.startPod(ctx, t, ns, httpdServer("srv"))
	c.startPod(ctx, t, ns, buildPod(restrictedPod("build", "sleep", "3600")))
	buildSrv := c.startPod(ctx, t, ns, buildPod(httpdServer("build-srv")))
	storage, err := c.podIP(ctx, c.config.StorageNamespace, "app.kubernetes.io/name=seaweedfs-filer")
	require.NoError(t, err)

	probes := []struct {
		name string
		from string
		host string
		port int
		open bool
	}{
		{"workload to workload", "client", srv, httpdPort, true},
		{"build Pod to workload", "build", srv, httpdPort, false},
		{"workload to build Pod", "client", buildSrv, httpdPort, false},
		{"build Pod to internet HTTPS", "build", "1.1.1.1", 443, true},
		{"workload to S3 (storage)", "client", storage, s3Port, true},
		{"build Pod to S3 (storage)", "build", storage, s3Port, false},
	}

	// Act + Assert
	for _, p := range probes {
		t.Run(p.name, func(t *testing.T) {
			got, err := c.reachable(ctx, ns, p.from, p.host, p.port)
			require.NoError(t, err)
			require.Equal(t, p.open, got, "%s:%d from %s reachable=%v, want %v", p.host, p.port, p.from, got, p.open)
		})
	}
}
