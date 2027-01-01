package verify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/client-go/kubernetes"
)

// Loaded is, for each replica, the fingerprint of the kubeconfig it holds for
// each cluster it knows. A replica that reports nothing is not in it.
type Loaded map[Pod]map[string]string

// Fingerprint is what kubeclient.Registry.Fingerprint reports for a kubeconfig
// file with this content.
func Fingerprint(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// CheckLoaded passes when the rollout of every service is complete and every
// ready replica holds exactly the connections in want (cluster ID to the
// fingerprint of its kubeconfig): the services re-read them while they run, so
// a changed Secret is not a restart, and this is how a caller sees that it
// arrived. A replica that still holds a cluster that is not in want, such as a
// removed one, fails too.
func CheckLoaded(ctx context.Context, platform kubernetes.Interface, services []Service,
	read func(ctx context.Context) (Loaded, error), want map[string]string) error {
	loaded, err := read(ctx)
	if err != nil {
		return fmt.Errorf("read the connections the replicas hold: %w", err)
	}
	var problems []error
	for _, s := range services {
		err := checkReplicas(ctx, platform, s, func(p Pod) string { return differences(p, loaded, want) })
		if err != nil {
			problems = append(problems, fmt.Errorf("%s/%s: %w", s.Namespace, s.ServiceAccount, err))
		}
	}
	return errors.Join(problems...)
}

func differences(p Pod, loaded Loaded, want map[string]string) string {
	held, known := loaded[p]
	if !known {
		return p.Name + " reports no connections"
	}
	var diffs []string
	for _, id := range slices.Sorted(maps.Keys(want)) {
		if held[id] != want[id] {
			diffs = append(diffs, "does not hold the current kubeconfig of "+id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(held)) {
		if _, wanted := want[id]; !wanted {
			diffs = append(diffs, "still holds "+id)
		}
	}
	if len(diffs) == 0 {
		return ""
	}
	return p.Name + " " + strings.Join(diffs, ", ")
}

// PrometheusLoaded reads the cluster and fingerprint labels of every replica's
// reachability series, in the Platform's Prometheus.
func PrometheusLoaded(platform kubernetes.Interface) func(context.Context) (Loaded, error) {
	return func(ctx context.Context) (Loaded, error) {
		raw, err := queryPrometheus(ctx, platform, reachableSeries)
		if err != nil {
			return nil, err
		}
		return parseLoaded(raw)
	}
}

func parseLoaded(raw []byte) (Loaded, error) {
	var response struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric struct {
					Namespace   string `json:"namespace"`
					Pod         string `json:"pod"`
					Cluster     string `json:"cluster"`
					Fingerprint string `json:"fingerprint"`
				} `json:"metric"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("parse the Prometheus response: %w", err)
	}
	if response.Status != "success" {
		return nil, fmt.Errorf("the query was refused by Prometheus: %s", response.Error)
	}
	loaded := Loaded{}
	for _, r := range response.Data.Result {
		pod := Pod{Namespace: r.Metric.Namespace, Name: r.Metric.Pod}
		if loaded[pod] == nil {
			loaded[pod] = map[string]string{}
		}
		loaded[pod][r.Metric.Cluster] = r.Metric.Fingerprint
	}
	return loaded, nil
}
