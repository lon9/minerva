package devcluster

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/services/application"
)

// TST-05 / B-04: how the admin services' Kubernetes client rate limit (PLATFORM_KUBE_QPS / _BURST)
// bounds CreateApplication and ListApplications latency. Set MINERVA_KUBE_LIMIT_BENCH to
// "<qps>:<arrivals per second>,..." (e.g. "5:5,5:20,20:20,50:50"). Each stage sends arrivals at a
// fixed rate for kubeLimitBenchSeconds and reports the latency of the service calls and the
// requests the apiserver saw.
const (
	kubeLimitBenchEnv     = "MINERVA_KUBE_LIMIT_BENCH"
	kubeLimitBenchSeconds = 10
	kubeLimitBenchBurstX  = 2 // burst = qps * this, the ratio of kubeclient.DefaultLimits
)

type kubeLimitStage struct {
	qps     float32
	arrival int
}

func parseKubeLimitStages(t *testing.T, raw string) []kubeLimitStage {
	t.Helper()
	var stages []kubeLimitStage
	for _, s := range strings.Split(raw, ",") {
		q, a, ok := strings.Cut(strings.TrimSpace(s), ":")
		require.True(t, ok, "stage %q must be <qps>:<arrivals per second>", s)
		qf, err := strconv.ParseFloat(q, 32)
		require.NoError(t, err)
		ai, err := strconv.Atoi(a)
		require.NoError(t, err)
		require.Positive(t, ai)
		stages = append(stages, kubeLimitStage{qps: float32(qf), arrival: ai})
	}
	return stages
}

// apiserverRequests sums apiserver_request_total over the resources one Application RPC touches.
func apiserverRequests(ctx context.Context, t *testing.T, c *cluster) float64 {
	t.Helper()
	out, err := c.typed.CoreV1().RESTClient().Get().AbsPath("/metrics").DoRaw(ctx)
	require.NoError(t, err)
	var total float64
	for _, l := range strings.Split(string(out), "\n") {
		if !strings.HasPrefix(l, "apiserver_request_total{") {
			continue
		}
		if !strings.Contains(l, `group="paas.dev"`) && !strings.Contains(l, `resource="namespaces"`) {
			continue
		}
		f := strings.Fields(l)
		if v, err := strconv.ParseFloat(f[len(f)-1], 64); err == nil {
			total += v
		}
	}
	return total
}

func TestKubeClientLimit_MeasuresApplicationRPCLatencyByQPS(t *testing.T) {
	raw := os.Getenv(kubeLimitBenchEnv)
	if raw == "" {
		t.Skipf("set %s=<qps>:<arrivals per second>[,...] to run the kube client limit measurement", kubeLimitBenchEnv)
	}
	stages := parseKubeLimitStages(t, raw)
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	projectID, environmentID := uuid.New().String(), uuid.New().String()
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Bench", ClusterID: "a"}}
	envKey := types.NamespacedName{Name: paasv1beta1.NamespaceName(environmentID)}
	kubeconfigs := map[string]string{"a": firstKubeconfigPath(t)}
	setupRegistry := kubeclient.NewRegistry(kubeconfigs)
	setup, err := setupRegistry.Client("a")
	require.NoError(t, err)
	onA := kubeclient.WithCluster(ctx, "a")
	// The cluster's own Orchestrator bootstraps the Namespace from the Environment CR.
	require.Eventually(t, func() bool {
		return envensure.New(kubeclient.NewRouted(setupRegistry), dir).Ensure(onA, projectID, environmentID) == nil
	}, 60*time.Second, time.Second, "Namespace for the Environment never became ready")
	t.Cleanup(func() {
		_ = setup.Delete(context.Background(), &paasv1beta1.Environment{Name: envKey.Name})
	})

	for si, st := range stages {
		limits := kubeclient.DefaultLimits()
		limits.QPS, limits.Burst = st.qps, int(st.qps*kubeLimitBenchBurstX)
		svc := application.NewService(kubeclient.NewRouted(kubeclient.NewRegistryWithLimits(kubeconfigs, limits)), dir)

		before := apiserverRequests(ctx, t, c)
		var mu sync.Mutex
		var createLat, listLat []time.Duration
		var errs int
		var firstErr error
		var wg sync.WaitGroup
		start := time.Now()
		total := st.arrival * kubeLimitBenchSeconds
		tick := time.Second / time.Duration(st.arrival)
		for i := range total {
			time.Sleep(time.Until(start.Add(time.Duration(i) * tick)))
			wg.Go(func() {
				t0 := time.Now()
				_, cerr := svc.CreateApplication(onA, application.CreateInput{
					ProjectID: projectID, EnvironmentID: environmentID, DisplayName: "b", Kind: paasv1beta1.ApplicationKindWeb,
					Name: fmt.Sprintf("b%d-%d", si, i),
				})
				cd := time.Since(t0)
				t1 := time.Now()
				_, _, lerr := svc.ListApplications(onA, projectID, environmentID, "", 50, "")
				ld := time.Since(t1)
				mu.Lock()
				defer mu.Unlock()
				createLat, listLat = append(createLat, cd), append(listLat, ld)
				if err := cmpErr(cerr, lerr); err != nil {
					errs++
					if firstErr == nil {
						firstErr = err
					}
				}
			})
		}
		wg.Wait()
		elapsed := time.Since(start)
		seen := apiserverRequests(ctx, t, c) - before
		t.Logf("stage qps=%v arrival=%d/s: %d RPC pairs in %s (errors %d, first: %v); create p50=%s p99=%s; list p50=%s p99=%s; apiserver requests %.0f (%.1f/s)",
			st.qps, st.arrival, total, elapsed.Round(time.Millisecond), errs, firstErr,
			durationPercentile(createLat, 0.5).Round(time.Millisecond), durationPercentile(createLat, 0.99).Round(time.Millisecond),
			durationPercentile(listLat, 0.5).Round(time.Millisecond), durationPercentile(listLat, 0.99).Round(time.Millisecond),
			seen, seen/elapsed.Seconds())
	}
}

func cmpErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}
