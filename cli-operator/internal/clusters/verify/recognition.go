// Package verify holds the acceptance checks of a joined workload cluster
// (ADR-0147, design docs/design/cluster-autoscaling-design.md 6.4). So far
// those are its registration, its composition, that the Platform's services
// recognise it and that other clusters refuse its audience.
package verify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Service is one Platform service that reaches the workload clusters, told
// apart by the ServiceAccount its rights are bound to.
type Service struct {
	Namespace      string
	ServiceAccount string
}

// Services mirrors deploy/dev/cluster/stack-values/kube-clusters.tsv (a test
// keeps the two equal). project-admin and iam-admin do not build a client per
// cluster, so they are checked another way.
var Services = []Service{
	{"application", "application-admin"},
	{"paas-system", "application-webhook"},
	{"release", "release-admin"},
	{"build", "build-admin"},
	{"config", "config-admin"},
	{"workloadobs", "workloadobs-admin"},
	{"database", "database-admin"},
	{"kv", "kv-admin"},
	{"workspace", "workspace-admin"},
	{"routing", "routing-admin"},
	{"function", "function-admin"},
}

// Pod names one replica.
type Pod struct {
	Namespace string
	Name      string
}

// Reachability is what each replica last reported about one cluster. A replica
// that does not know the cluster is not in it.
type Reachability map[Pod]bool

// CheckRecognition passes when every replica of every service knows the cluster
// and reaches it. The services read their cluster list once, at start, so a
// rollout must have finished, and a replica is checked by name: a count of the
// ones reporting success would miss the one reporting nothing.
func CheckRecognition(ctx context.Context, platform kubernetes.Interface,
	read func(ctx context.Context) (Reachability, error)) error {
	reachable, err := read(ctx)
	if err != nil {
		return fmt.Errorf("read the reachability metric: %w", err)
	}
	var problems []error
	for _, s := range Services {
		if err := checkService(ctx, platform, s, reachable); err != nil {
			problems = append(problems, fmt.Errorf("%s/%s: %w", s.Namespace, s.ServiceAccount, err))
		}
	}
	return errors.Join(problems...)
}

func checkService(ctx context.Context, platform kubernetes.Interface, s Service, reachable Reachability) error {
	return checkReplicas(ctx, platform, s, func(p Pod) string {
		switch ok, known := reachable[p]; {
		case !known:
			return p.Name + " reports nothing about the cluster"
		case !ok:
			return p.Name + " cannot reach the cluster"
		}
		return ""
	})
}

// checkReplicas requires the rollout of s to be complete and every ready
// replica to be counted, and collects what problem names for each replica.
func checkReplicas(ctx context.Context, platform kubernetes.Interface, s Service, problem func(Pod) string) error {
	deployment, err := deploymentOf(ctx, platform, s)
	if err != nil {
		return err
	}
	if err := rolledOut(deployment); err != nil {
		return err
	}
	pods, err := readyPods(ctx, platform, deployment)
	if err != nil {
		return err
	}
	if want := int(deployment.Status.ReadyReplicas); len(pods) != want {
		return fmt.Errorf("found %d ready Pod(s), the Deployment reports %d", len(pods), want)
	}
	var problems []string
	for _, name := range pods {
		if msg := problem(Pod{Namespace: s.Namespace, Name: name}); msg != "" {
			problems = append(problems, msg)
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func deploymentOf(ctx context.Context, platform kubernetes.Interface, s Service) (*appsv1.Deployment, error) {
	list, err := platform.AppsV1().Deployments(s.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list Deployments: %w", err)
	}
	var found []appsv1.Deployment
	for _, d := range list.Items {
		if d.Spec.Template.Spec.ServiceAccountName == s.ServiceAccount {
			found = append(found, d)
		}
	}
	switch len(found) {
	case 1:
		return &found[0], nil
	case 0:
		return nil, errors.New("there is no Deployment running as this ServiceAccount")
	default:
		return nil, fmt.Errorf("%d Deployments run as this ServiceAccount, want one", len(found))
	}
}

// rolledOut requires that only replicas of the current template remain, all of
// them ready.
func rolledOut(d *appsv1.Deployment) error {
	want := int32(1)
	if d.Spec.Replicas != nil {
		want = *d.Spec.Replicas
	}
	if want == 0 {
		return errors.New("the Deployment has no replica")
	}
	st := d.Status
	if st.ObservedGeneration < d.Generation || st.Replicas != want || st.UpdatedReplicas != want || st.ReadyReplicas != want {
		return fmt.Errorf("the rollout is not complete: want %d, have %d (%d updated, %d ready)",
			want, st.Replicas, st.UpdatedReplicas, st.ReadyReplicas)
	}
	return nil
}

// readyPods are the ready Pods the Deployment selects. A terminating one is on
// its way out and is not counted by the Deployment either.
func readyPods(ctx context.Context, platform kubernetes.Interface, d *appsv1.Deployment) ([]string, error) {
	selector, err := metav1.LabelSelectorAsSelector(d.Spec.Selector)
	if err != nil {
		return nil, fmt.Errorf("selector of %s: %w", d.Name, err)
	}
	pods, err := platform.CoreV1().Pods(d.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, fmt.Errorf("list Pods: %w", err)
	}
	var names []string
	for _, p := range pods.Items {
		ready := slices.ContainsFunc(p.Status.Conditions, func(c corev1.PodCondition) bool {
			return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
		})
		if ready && p.DeletionTimestamp == nil {
			names = append(names, p.Name)
		}
	}
	return names, nil
}

// The Platform's Prometheus, as the prometheus chart names it.
const (
	prometheusNamespace = "monitoring"
	prometheusService   = "prometheus"
	prometheusPort      = "9090"
	// reachableSeries is kubeclient.ReachableMetricName as Prometheus shows it.
	reachableSeries = "minerva_kube_cluster_reachable"
)

// PrometheusReachability asks the Platform's Prometheus through the
// apiserver's Service proxy, so the Platform kubeconfig is all it needs (it
// must allow services/proxy in monitoring). clusterID goes into the query as it
// is, so it must be a validated cluster ID.
func PrometheusReachability(platform kubernetes.Interface, clusterID string) func(context.Context) (Reachability, error) {
	return func(ctx context.Context) (Reachability, error) {
		raw, err := queryPrometheus(ctx, platform, fmt.Sprintf("%s{cluster=%q}", reachableSeries, clusterID))
		if err != nil {
			return nil, err
		}
		return parseReachability(raw)
	}
}

func queryPrometheus(ctx context.Context, platform kubernetes.Interface, query string) ([]byte, error) {
	raw, err := platform.CoreV1().Services(prometheusNamespace).
		ProxyGet("http", prometheusService, prometheusPort, "api/v1/query", map[string]string{"query": query}).
		DoRaw(ctx)
	if err != nil {
		return nil, fmt.Errorf("query Prometheus: %w", err)
	}
	return raw, nil
}

func parseReachability(raw []byte) (Reachability, error) {
	var response struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric struct {
					Namespace string `json:"namespace"`
					Pod       string `json:"pod"`
				} `json:"metric"`
				// Value is [unix time, "value"].
				Value [2]any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("parse the Prometheus response: %w", err)
	}
	if response.Status != "success" {
		return nil, fmt.Errorf("the query was refused by Prometheus: %s", response.Error)
	}
	reachable := make(Reachability, len(response.Data.Result))
	for _, r := range response.Data.Result {
		reachable[Pod{Namespace: r.Metric.Namespace, Name: r.Metric.Pod}] = r.Value[1] == "1"
	}
	return reachable, nil
}

// WaitFor runs check until it passes or ctx ends, waiting interval between
// tries: one reading is not a verdict, since the metric lags by a probe and a
// scrape interval.
func WaitFor(ctx context.Context, interval time.Duration, check func(context.Context) error) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var last error
	for {
		err := check(ctx)
		if err == nil {
			return nil
		}
		// A try that the end of ctx cut short does not replace what was seen
		// before it.
		if last == nil || ctx.Err() == nil {
			last = err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w; last failure: %w", ctx.Err(), last)
		case <-ticker.C:
		}
	}
}
