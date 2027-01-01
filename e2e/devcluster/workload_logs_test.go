package devcluster

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/kubeclient"
	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	"github.com/lon9/minerva/proto/paas/workloadobs/v1/workloadobsv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/workloadobs"
)

const (
	workloadObsClusterID = "dev"
	logsNamespace        = "monitoring"
	// Fluent Bit rescans for new log files on refresh_interval and flushes
	// every second, so a fresh Pod's first line takes a few seconds.
	logsArrivalTimeout = 90 * time.Second
)

// logsHarness is the real workloadobs Server reading the dev cluster's
// VictoriaLogs through the apiserver service proxy (ADR-0099). Only the
// authorization and the Environment→cluster lookup are stubbed.
type logsHarness struct {
	client workloadobsv1connect.WorkloadObservabilityServiceClient
	// owners maps environment_id to the project that owns it.
	owners map[string]string
}

func devClusterKubeconfig(t *testing.T) string {
	t.Helper()
	if path := os.Getenv(kubeconfigEnv); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	return filepath.Join(home, ".local/state/minerva/dev-cluster/kubeconfig")
}

func (c *cluster) logsHarness(t *testing.T) *logsHarness {
	t.Helper()
	if _, err := c.typed.CoreV1().Services(logsNamespace).Get(context.Background(), "victorialogs", metav1.GetOptions{}); err != nil {
		t.Skipf("victorialogs is not installed on the dev cluster; run `make dev-cluster-up FEATURES=workloadobs`: %v", err)
	}
	h := &logsHarness{owners: map[string]string{}}
	registry := kubeclient.NewRegistry(map[string]string{workloadObsClusterID: devClusterKubeconfig(t)})
	logs := workloadobs.NewVictoriaLogs(workloadobs.NewRegistryTransport(registry),
		workloadobs.ProxyTarget{Namespace: logsNamespace, Service: "victorialogs", Port: "9428"})
	h.client = serveWorkloadObs(t, h, logs, nil)
	return h
}

// serveWorkloadObs runs the real workloadobs Server over HTTP/2 and returns a
// client for it. owners maps environment_id to the project that owns it.
func serveWorkloadObs(t *testing.T, h *logsHarness, logs workloadobs.LogSource, metrics workloadobs.MetricSource) workloadobsv1connect.WorkloadObservabilityServiceClient {
	t.Helper()
	lookup := func(_ context.Context, projectID, environmentID string) (string, error) {
		if owner, ok := h.owners[environmentID]; ok && owner == projectID {
			return workloadObsClusterID, nil
		}
		return "", kubeclient.ErrScopeNotFound
	}
	server := workloadobs.NewServer(authztest.NewAllowAllPermissionChecker(), lookup, logs, metrics)
	rpc := connect.NewServer()
	workloadobsv1connect.RegisterWorkloadObservabilityServiceHandler(rpc, server)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	ts := httptest.NewUnstartedServer(mux)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return workloadobsv1connect.NewWorkloadObservabilityServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL, connecthttp.WithReadMaxBytes(0))))
}

// startLoggingWorkload runs a Pod labelled as the Application appID that prints
// marker once a second, in a new Environment of a new Project.
func (c *cluster) startLoggingWorkload(ctx context.Context, t *testing.T, h *logsHarness, appID, marker string) (projectID, environmentID string) {
	t.Helper()
	projectID, environmentID = c.environmentIDs(ctx, t)
	h.owners[environmentID] = projectID
	pod := restrictedPod("logger", "sh", "-c", fmt.Sprintf("while true; do echo %s; sleep 1; done", marker))
	pod.Labels[paasv1beta1.LabelWorkloadKind] = paasv1beta1.WorkloadKindApplication
	pod.Labels[paasv1beta1.LabelWorkloadID] = appID
	c.startPod(ctx, t, paasv1beta1.NamespaceName(environmentID), pod)
	return projectID, environmentID
}

// logMessages reads the workload's logs through the service as the caller the
// Traefik ForwardAuth would have set.
func (h *logsHarness) logMessages(ctx context.Context, projectID, environmentID, appID string) ([]string, error) {
	req := &workloadobsv1.GetWorkloadLogsRequest{
		ProjectId: projectID, EnvironmentId: environmentID, WorkloadId: appID,
		WorkloadKind: workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION,
	}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "user-1")
	stream, err := h.client.GetWorkloadLogs(connecttest.ClientRequest(ctx, req))
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var messages []string
	var streamErr error
	for {
		msg, err := stream.Receive()
		if err != nil {
			streamErr = err
			break
		}
		messages = append(messages, msg.GetMessage())
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}
	return messages, streamErr
}

func TestWorkloadLogs_CollectedFromRealPodAndIsolatedPerWorkload(t *testing.T) {
	// Arrange
	c := connectCluster(t)
	h := c.logsHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	appA, appB := uuid.New().String(), uuid.New().String()
	markerA, markerB := "marker-a-"+uuid.New().String()[:8], "marker-b-"+uuid.New().String()[:8]
	projectA, envA := c.startLoggingWorkload(ctx, t, h, appA, markerA)
	projectB, envB := c.startLoggingWorkload(ctx, t, h, appB, markerB)

	// Act / Assert: each workload's own lines arrive...
	require.Eventually(t, func() bool {
		got, err := h.logMessages(ctx, projectA, envA, appA)
		return err == nil && contains(got, markerA)
	}, logsArrivalTimeout, 2*time.Second, "workload A's log line never reached GetWorkloadLogs")

	// ...and never another workload's, nor another Project's.
	got, err := h.logMessages(ctx, projectA, envA, appA)
	require.NoError(t, err)
	require.False(t, contains(got, markerB), "workload A's logs include workload B's line")

	crossWorkload, err := h.logMessages(ctx, projectB, envB, appA)
	require.NoError(t, err)
	require.Empty(t, crossWorkload, "app A's id under B's environment must not match any line")

	_, err = h.logMessages(ctx, projectB, envA, appA)
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err), "Project B must not read Project A's environment")
}

func contains(lines []string, want string) bool {
	return slices.Contains(lines, want)
}
