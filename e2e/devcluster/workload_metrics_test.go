package devcluster

import (
	"context"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/workloadid"
	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/orchestrator"
	"github.com/lon9/minerva/services/release"
	"github.com/lon9/minerva/services/workloadobs"
)

const (
	// The stack's prometheus release (deploy/helm/prometheus) lives in the
	// monitoring namespace and scrapes Traefik every 5s.
	prometheusNamespace = "monitoring"
	appsDomain          = "apps.example.test"
	// A non-root image that listens on 8080: the Orchestrator forces
	// runAsNonRoot, which a stock busybox image would not satisfy.
	webImage = "nginxinc/nginx-unprivileged:1.27-alpine"
	// Prometheus' rate() needs two scrapes inside its 1m window after the
	// first request, and the Application's Pod has to be pulled and started.
	metricsArrivalTimeout = 4 * time.Minute
)

// startWebApplication runs the real ApplicationReconciler on a web Application
// with a RollingUpdate Release (the default strategy) until its Deployment is
// available, in a new Environment of a new Project. It returns the hostname
// Traefik routes to it.
func (c *cluster) startWebApplication(ctx context.Context, t *testing.T, h *logsHarness) (projectID, environmentID, appID, host string) {
	t.Helper()
	projectID, environmentID = c.environmentIDs(ctx, t)
	h.owners[environmentID] = projectID
	namespace := paasv1beta1.NamespaceName(environmentID)

	appID = workloadid.New(workloadid.Application)
	hostLabel := "e2e-" + uuid.New().String()[:8]
	app := &paasv1beta1.Application{
		Name: appID, Namespace: namespace,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelEnvironmentID: environmentID,
			paasv1beta1.LabelHostname: hostLabel,
		},
		// PUBLIC: the test requests the route directly, with no workload-auth in the cluster.
		Spec: paasv1beta1.ApplicationSpec{
			Name: "metrics-e2e", DisplayName: "metrics-e2e", Kind: paasv1beta1.ApplicationKindWeb,
			Access: &paasv1beta1.ApplicationAccess{Auth: paasv1beta1.ApplicationAuthPublic},
		},
	}
	require.NoError(t, c.ctrl.Create(ctx, app))

	b, err := build.NewService(c.ctrl).TriggerBuild(ctx, build.TriggerInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: appID, Builder: paasv1beta1.BuilderBuildKit,
		Source: paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceGit, Git: &paasv1beta1.GitSource{URL: "https://git.example.test/acme/web.git", Ref: "main"}},
	})
	require.NoError(t, err)
	c.succeed(ctx, t, b, webImage)
	rel, err := release.NewService(c.ctrl).CreateRelease(ctx, release.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ApplicationID: appID, BuildID: b.Name,
		Container: paasv1beta1.ContainerSpec{Port: 8080},
	})
	require.NoError(t, err)
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(app), app))
	app.Spec.ActiveReleaseRef = rel.Name
	require.NoError(t, c.ctrl.Update(ctx, app))

	cfg := c.config
	cfg.AppsBaseDomain = appsDomain
	reconciler := &orchestrator.ApplicationReconciler{Client: c.ctrl, Config: cfg}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(app)}
	require.Eventually(t, func() bool {
		if _, err := reconciler.Reconcile(ctx, req); err != nil {
			return false
		}
		var d appsv1.Deployment
		if err := c.ctrl.Get(ctx, types.NamespacedName{Namespace: namespace, Name: appID}, &d); err != nil {
			return false
		}
		return d.Status.AvailableReplicas >= 1
	}, 3*time.Minute, 3*time.Second, "Application %s never became available", appID)
	return projectID, environmentID, appID, hostLabel + "." + appsDomain
}

// sendTraffic runs a Pod that requests host through Traefik's tenant
// entryPoint (443) for the length of the test, as an outside client would.
func (c *cluster) sendTraffic(ctx context.Context, t *testing.T, host string) {
	t.Helper()
	script := fmt.Sprintf(`while true; do curl -sk -o /dev/null --connect-to %[1]s:443:traefik.traefik.svc:443 https://%[1]s/; sleep 0.5; done`, host)
	pod := &corev1.Pod{
		Name: "traffic-" + uuid.New().String()[:8], Namespace: "default",
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			Containers:    []corev1.Container{{Name: "curl", Image: "curlimages/curl:8.11.1", Command: []string{"sh", "-c", script}}},
		},
	}
	_, err := c.typed.CoreV1().Pods("default").Create(ctx, pod, metav1.CreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = c.typed.CoreV1().Pods("default").Delete(context.Background(), pod.Name, metav1.DeleteOptions{GracePeriodSeconds: new(int64)})
	})
}

func (h *logsHarness) requestRate(ctx context.Context, projectID, environmentID, appID string) ([]float64, error) {
	now := time.Now()
	req := &workloadobsv1.GetWorkloadMetricsRequest{
		ProjectId: projectID, EnvironmentId: environmentID, WorkloadId: appID,
		WorkloadKind: workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION,
		Metric:       workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE,
		StartTime:    timestamppb.New(now.Add(-5 * time.Minute)), EndTime: timestamppb.New(now),
	}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "user-1")
	resp, err := h.client.GetWorkloadMetrics(connecttest.ClientRequest(ctx, req))
	if err != nil {
		return nil, err
	}
	values := make([]float64, 0, len(resp.GetPoints()))
	for _, p := range resp.GetPoints() {
		values = append(values, p.GetValue())
	}
	return values, nil
}

func anyPositive(values []float64) bool {
	for _, v := range values {
		if v > 0 {
			return true
		}
	}
	return false
}

func (c *cluster) metricsHarness(t *testing.T) *logsHarness {
	t.Helper()
	if _, err := c.typed.CoreV1().Services(prometheusNamespace).Get(context.Background(), "prometheus", metav1.GetOptions{}); err != nil {
		t.Skipf("prometheus is not installed on the dev cluster; run `make dev-cluster-up`: %v", err)
	}
	h := &logsHarness{owners: map[string]string{}}
	registry := kubeclient.NewRegistry(map[string]string{workloadObsClusterID: devClusterKubeconfig(t)})
	metrics := workloadobs.NewPrometheus(workloadobs.NewRegistryTransport(registry),
		workloadobs.ProxyTarget{Namespace: prometheusNamespace, Service: "prometheus", Port: "9090"})
	h.client = serveWorkloadObs(t, h, nil, metrics)
	return h
}

// Traefik names the backend of an IngressRoute that points at a Service
// "<ns>-<route>-<hash>@kubernetescrd" (RollingUpdate) and Flagger's backends
// "<ns>-<app>-primary|canary-<port>". REQUEST_RATE has to find the series of a
// real, default-strategy Application through Traefik and Prometheus, and only
// that Application's.
func TestWorkloadMetrics_RequestRateOfARealApplicationBehindTraefik(t *testing.T) {
	// Arrange
	c := connectCluster(t)
	c.requireNoInClusterController(t, "paas-system", "orchestrator")
	h := c.metricsHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	projectID, environmentID, appID, host := c.startWebApplication(ctx, t, h)

	// Act
	c.sendTraffic(ctx, t, host)

	// Assert: the Application's own traffic shows up...
	require.Eventually(t, func() bool {
		values, err := h.requestRate(ctx, projectID, environmentID, appID)
		return err == nil && anyPositive(values)
	}, metricsArrivalTimeout, 5*time.Second, "REQUEST_RATE of %s never became positive", appID)

	// ...another workload in the same Environment sees none of it...
	other, err := h.requestRate(ctx, projectID, environmentID, workloadid.New(workloadid.Application))
	require.NoError(t, err)
	require.Empty(t, other, "an Application without traffic must not read this Application's series")

	// ...and another Project cannot name this Environment at all.
	_, err = h.requestRate(ctx, uuid.New().String(), environmentID, appID)
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
}
