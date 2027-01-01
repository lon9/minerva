package devcluster

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

const (
	// `make dev-cluster-up FEATURES=metering` (deploy/dev/cluster/usage.sh) installs kube-state-metrics and a
	// Prometheus running deploy/helm/prometheus/rules/project-usage-rules.yml here.
	usagePrometheusNamespace = "monitoring"
	usagePrometheusService   = "prometheus"
	usagePrometheusPort      = "9090"
	// The rules evaluate every 30s over kube-state-metrics' 15s scrape, and the Pods have to be
	// scheduled and started first.
	usageRulesTimeout = 5 * time.Minute
)

// usageProbe is one Pod of the scenario and the series it must produce.
type usageProbe struct {
	name    string
	labels  map[string]string
	cpu     string
	memory  string
	service string // the service label the Pod is counted under, or "" when it must not be counted
}

// promVector is the part of /api/v1/query's instant vector the test reads.
type promVector struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Value  [2]any            `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// queryUsagePrometheus runs an instant query through the apiserver's Service proxy, so the test
// needs no port-forward. It returns the samples by their service label.
func (c *cluster) queryUsagePrometheus(ctx context.Context, query string) (map[string]float64, error) {
	raw, err := c.typed.CoreV1().Services(usagePrometheusNamespace).
		ProxyGet("http", usagePrometheusService, usagePrometheusPort, "api/v1/query", map[string]string{"query": query}).
		DoRaw(ctx)
	if err != nil {
		return nil, err
	}
	var vec promVector
	if err := json.Unmarshal(raw, &vec); err != nil {
		return nil, fmt.Errorf("decode %q: %w", raw, err)
	}
	if vec.Status != "success" {
		return nil, fmt.Errorf("query %q: status %s", query, vec.Status)
	}
	byService := map[string]float64{}
	for _, r := range vec.Data.Result {
		text, ok := r.Value[1].(string)
		if !ok {
			return nil, fmt.Errorf("query %q: sample value %v is not a string", query, r.Value[1])
		}
		v, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, err
		}
		byService[r.Metric["service"]] = v
	}
	return byService, nil
}

// quantityValue is a Kubernetes quantity such as "200m" as a float, in the unit Prometheus reports.
func quantityValue(text string) float64 {
	q := resource.MustParse(text)
	return q.AsApproximateFloat64()
}

func usageProbePod(p usageProbe) *corev1.Pod {
	pod := restrictedPod(p.name, "sleep", "3600")
	maps.Copy(pod.Labels, p.labels)
	// Equal requests and limits keep the Pod admissible under any quota the Environment sets.
	list := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(p.cpu), corev1.ResourceMemory: resource.MustParse(p.memory)}
	pod.Spec.Containers[0].Resources = corev1.ResourceRequirements{Requests: list, Limits: list}
	return pod
}

// The recording rules turn kube-state-metrics' Pod series into paas:project_{cpu,memory}_requests
// by Project and service (ADR-0123). Their output format is what workloadobs-admin's fixed
// PromQL templates read, so it is pinned against a real Prometheus: the Project comes from the
// Namespace label, the service from the Pod's paas.dev/workload-kind, an unlabelled Pod counts as
// "unknown", and a Build Pod is left out because build-admin meters it as `build`.
func TestUsageRules_RecordRequestsByProjectAndService(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), usageRulesTimeout+time.Minute)
	defer cancel()
	if _, err := c.typed.CoreV1().Services(usagePrometheusNamespace).Get(ctx, usagePrometheusService, metav1.GetOptions{}); errors.IsNotFound(err) {
		t.Skipf("Prometheus %s/%s not found; run `make dev-cluster-up FEATURES=metering`", usagePrometheusNamespace, usagePrometheusService)
	} else {
		require.NoError(t, err)
	}

	// Arrange: one Environment (so the Namespace carries the Project label) with a Pod per service.
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	probes := []usageProbe{
		{name: "usage-app", labels: map[string]string{paasv1beta1.LabelWorkloadKind: paasv1beta1.WorkloadKindApplication}, cpu: "200m", memory: "64Mi", service: "application"},
		{name: "usage-job", labels: map[string]string{paasv1beta1.LabelWorkloadKind: paasv1beta1.WorkloadKindJob}, cpu: "100m", memory: "32Mi", service: "job"},
		{name: "usage-unlabelled", labels: map[string]string{}, cpu: "100m", memory: "32Mi", service: "unknown"},
		{name: "usage-build", labels: map[string]string{paasv1beta1.LabelWorkloadKind: paasv1beta1.WorkloadKindJob, build.LabelBuildID: "build-1"}, cpu: "500m", memory: "256Mi"},
	}
	wantCPU, wantMemory := map[string]float64{}, map[string]float64{}
	for _, p := range probes {
		c.startPod(ctx, t, namespace, usageProbePod(p))
		if p.service != "" {
			wantCPU[p.service] = quantityValue(p.cpu)
			wantMemory[p.service] = quantityValue(p.memory)
		}
	}

	// Act + Assert: the rules catch up once kube-state-metrics has scraped the Pods.
	selector := fmt.Sprintf(`{project_id=%q}`, projectID)
	var gotCPU, gotMemory map[string]float64
	require.Eventually(t, func() bool {
		var errCPU, errMemory error
		gotCPU, errCPU = c.queryUsagePrometheus(ctx, "paas:project_cpu_requests_cores"+selector)
		gotMemory, errMemory = c.queryUsagePrometheus(ctx, "paas:project_memory_requests_bytes"+selector)
		return errCPU == nil && errMemory == nil && len(gotCPU) == len(wantCPU) && len(gotMemory) == len(wantMemory)
	}, usageRulesTimeout, 10*time.Second, "rules did not record the Project's series")
	require.Equal(t, len(wantCPU), len(gotCPU))
	for service, want := range wantCPU {
		require.InDelta(t, want, gotCPU[service], 1e-9, "cpu %s", service)
		require.InDelta(t, wantMemory[service], gotMemory[service], 1, "memory %s", service)
	}
	require.NotContains(t, gotCPU, "build", "Build Pods are metered by build-admin, not as compute")

	heartbeat, err := c.queryUsagePrometheus(ctx, "paas:usage_rules_heartbeat")
	require.NoError(t, err)
	require.Equal(t, map[string]float64{"": 1}, heartbeat, "the heartbeat tells an empty result from lost data")
}
