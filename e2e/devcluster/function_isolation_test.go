package devcluster

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	knativeServingNamespace = "knative-serving"
	functionInternalPort    = 9082
	queueProxyMetricsPort   = 9091
	scratchPrometheusNS     = "tenant-isolation-prometheus"
)

// functionServer is a Pod labelled like a Knative Function Pod that listens on
// the app port and on the queue-proxy metrics port.
func functionServer(name string) *corev1.Pod {
	pod := restrictedPod(name, "sh", "-c", fmt.Sprintf(
		"mkdir -p /tmp/www && echo ok > /tmp/www/index.html && "+
			"httpd -p %d -h /tmp/www && httpd -f -p %d -h /tmp/www", httpdPort, queueProxyMetricsPort))
	pod.Labels["paas.dev/workload-kind"] = "function"
	return pod
}

// scratchNamespace creates a throwaway namespace and removes it after the test.
func (c *cluster) scratchNamespace(ctx context.Context, t *testing.T, name string) {
	t.Helper()
	_ = c.typed.CoreV1().Namespaces().Delete(ctx, name, metav1.DeleteOptions{})
	require.Eventually(t, func() bool {
		_, err := c.typed.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
		return err != nil
	}, 2*time.Minute, time.Second, "previous namespace %s did not terminate", name)
	_, err := c.typed.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		Name: name,
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = c.typed.CoreV1().Namespaces().Delete(context.Background(), name, metav1.DeleteOptions{})
	})
}

// TestFunctionIsolation_RealClusterEnforcesKnativePolicies is the post-deploy
// check for the extra NetworkPolicies an Environment gets when Knative is on
// (allow-ingress-from-knative-serving, allow-egress-to-own-functions,
// allow-ingress-from-prometheus): each opens exactly its one path, and the
// ADR-0081 isolation still holds with them present.
func TestFunctionIsolation_RealClusterEnforcesKnativePolicies(t *testing.T) {
	c := connectCluster(t)
	if _, err := c.typed.CoreV1().Namespaces().Get(context.Background(), knativeServingNamespace, metav1.GetOptions{}); err != nil {
		t.Skipf("Knative Serving is not installed (%v); run `make dev-cluster-up FEATURES=function`", err)
	}
	c.config.KnativeEnabled = true
	c.config.PrometheusNamespace = scratchPrometheusNS
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// Arrange
	c.scratchNamespace(ctx, t, scratchPrometheusNS)
	nsA, nsB := c.environment(ctx, t), c.environment(ctx, t)
	c.startPod(ctx, t, nsA, restrictedPod("client", "sleep", "3600"))
	fnA := c.startPod(ctx, t, nsA, functionServer("fn"))
	appA := c.startPod(ctx, t, nsA, httpdServer("app"))
	c.startPod(ctx, t, nsB, restrictedPod("client", "sleep", "3600"))
	t.Cleanup(func() {
		_ = c.typed.CoreV1().Pods(knativeServingNamespace).Delete(context.Background(),
			"tenant-isolation-probe", metav1.DeleteOptions{})
	})
	c.startPod(ctx, t, knativeServingNamespace, restrictedPod("tenant-isolation-probe", "sleep", "3600"))
	c.startPod(ctx, t, scratchPrometheusNS, restrictedPod("probe", "sleep", "3600"))
	traefik, err := c.podIP(ctx, c.config.TraefikNamespace, "app.kubernetes.io/name=traefik")
	require.NoError(t, err)

	probes := []struct {
		name   string
		ns     string
		pod    string
		host   string
		port   int
		expect bool
	}{
		{"Environment to Traefik fninternal entryPoint", nsA, "client", traefik, functionInternalPort, true},
		{"Environment to Traefik gateway entryPoint", nsA, "client", traefik, traefikGatewayPort, true},
		{"Environment to non-gateway Traefik port", nsA, "client", traefik, traefikOtherPort, false},
		{"knative-serving to Function app port", knativeServingNamespace, "tenant-isolation-probe", fnA, httpdPort, true},
		{"knative-serving to non-Function Pod", knativeServingNamespace, "tenant-isolation-probe", appA, httpdPort, true},
		{"other Environment to Function app port", nsB, "client", fnA, httpdPort, false},
		{"Prometheus namespace to Function metrics port", scratchPrometheusNS, "probe", fnA, queueProxyMetricsPort, true},
		{"Prometheus namespace to Function app port", scratchPrometheusNS, "probe", fnA, httpdPort, false},
		{"Prometheus namespace to non-Function Pod", scratchPrometheusNS, "probe", appA, httpdPort, false},
		{"other Environment to Function metrics port", nsB, "client", fnA, queueProxyMetricsPort, false},
		{"Function Pod to K8s API via Service IP", nsA, "client", "10.96.0.1", 443, false},
		{"Function Pod to cloud metadata address", nsA, "client", metadataAddress, 80, false},
	}

	// Act + Assert
	for _, p := range probes {
		t.Run(p.name, func(t *testing.T) {
			got, err := c.reachable(ctx, p.ns, p.pod, p.host, p.port)
			require.NoError(t, err)
			require.Equal(t, p.expect, got, "%s:%d reachable=%v, want %v", p.host, p.port, got, p.expect)
		})
	}
}

// httpStatusFromInternalEntryPoint reports whether a request to the fninternal
// entryPoint with the given Host header answers with the status line.
func (c *cluster) httpStatusFromInternalEntryPoint(ctx context.Context, ns, pod, traefik, host, status string) (bool, error) {
	script := fmt.Sprintf("wget -S -q -O- -T %d --header 'Host: %s' http://%s:%d/ 2>&1 | grep -q 'HTTP/1.1 %s'",
		probeTimeoutSecs, host, traefik, functionInternalPort, status)
	return c.exec(ctx, ns, pod, script)
}

// TestFunctionIsolation_RealClusterAdmitsOnlyOwnFunctionHostsOnTheInternalEntryPoint
// pins DES-04 (ADR-0111 Decision 3): the fninternal entryPoint carries no auth, so
// an Environment may name only Functions of its own Namespace in the Host header.
// The other Environment's Host is refused by Cilium's L7 policy (403) before it
// reaches Traefik; an own Host passes through and Traefik answers 404 for the
// Function that does not exist.
func TestFunctionIsolation_RealClusterAdmitsOnlyOwnFunctionHostsOnTheInternalEntryPoint(t *testing.T) {
	c := connectCluster(t)
	if _, err := c.typed.CoreV1().Namespaces().Get(context.Background(), knativeServingNamespace, metav1.GetOptions{}); err != nil {
		t.Skipf("Knative Serving is not installed (%v); run `make dev-cluster-up FEATURES=function`", err)
	}
	c.config.KnativeEnabled = true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// Arrange
	nsA, nsB := c.environment(ctx, t), c.environment(ctx, t)
	c.startPod(ctx, t, nsA, restrictedPod("client", "sleep", "3600"))
	traefik, err := c.podIP(ctx, c.config.TraefikNamespace, "app.kubernetes.io/name=traefik")
	require.NoError(t, err)

	cases := []struct {
		name   string
		host   string
		status string
	}{
		{"own Environment's Function host passes to Traefik", "fn-x." + nsA + ".svc", "404"},
		{"own Environment's Function host with the port passes to Traefik", "fn-x." + nsA + ".svc:80", "404"},
		{"other Environment's Function host is refused", "fn-x." + nsB + ".svc", "403"},
		{"unrelated host is refused", "fn-x.example.com", "403"},
	}

	// Act + Assert
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Eventually(t, func() bool {
				got, err := c.httpStatusFromInternalEntryPoint(ctx, nsA, "client", traefik, tc.host, tc.status)
				return err == nil && got
			}, time.Minute, 2*time.Second, "Host %q should answer %s", tc.host, tc.status)
		})
	}
}
