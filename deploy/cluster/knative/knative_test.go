// Package knative holds the cluster-wide Knative Serving settings of the FaaS
// data plane (ADR-0108, docs/design/function-design.md 4章) and the tests that pin them.
package knative

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type configMap struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
}

func load(t *testing.T, file string) configMap {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var cm configMap
	if err := yaml.Unmarshal(raw, &cm); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return cm
}

func TestConfigMaps_PatchTheKnativeServingConfigMapOfTheSameName(t *testing.T) {
	for file, name := range map[string]string{
		"config-features.yaml":      "config-features",
		"config-autoscaler.yaml":    "config-autoscaler",
		"config-observability.yaml": "config-observability",
	} {
		cm := load(t, file)
		if cm.Kind != "ConfigMap" || cm.Metadata.Name != name || cm.Metadata.Namespace != "knative-serving" {
			t.Errorf("%s = %s %s/%s, want ConfigMap knative-serving/%s", file, cm.Kind, cm.Metadata.Namespace, cm.Metadata.Name, name)
		}
	}
}

// The three flags let the Reconciler set runtimeClassName and runAsUser and let
// Knative add the restricted-PSS defaults (spike S2); without them the Pod is
// rejected by the gVisor/PSS admission policies of env-* namespaces.
func TestConfigFeatures_EnablesRuntimeClassSecurityContextAndSecureDefaults(t *testing.T) {
	cm := load(t, "config-features.yaml")
	for _, k := range []string{"kubernetes.podspec-runtimeclassname", "kubernetes.podspec-securitycontext", "secure-pod-defaults"} {
		if cm.Data[k] != "enabled" {
			t.Errorf("%s = %q, want enabled", k, cm.Data[k])
		}
	}
}

// Functions are created at scale zero and woken by the activator, and the
// platform-wide idle grace period is ADR-0109's 30s.
func TestConfigAutoscaler_AllowsZeroInitialScaleWithTheADR0109GracePeriod(t *testing.T) {
	cm := load(t, "config-autoscaler.yaml")
	if cm.Data["allow-zero-initial-scale"] != "true" {
		t.Errorf("allow-zero-initial-scale = %q, want true", cm.Data["allow-zero-initial-scale"])
	}
	if cm.Data["scale-to-zero-grace-period"] != "30s" {
		t.Errorf("scale-to-zero-grace-period = %q, want 30s", cm.Data["scale-to-zero-grace-period"])
	}
}

// Knative 1.23 exports no metrics by default; workloadobs reads the
// queue-proxy's kn_serving_invocation_duration_seconds_* (deploy/helm/prometheus).
func TestConfigObservability_ExportsPrometheusMetrics(t *testing.T) {
	cm := load(t, "config-observability.yaml")
	for _, k := range []string{"metrics-protocol", "request-metrics-protocol"} {
		if cm.Data[k] != "prometheus" {
			t.Errorf("%s = %q, want prometheus", k, cm.Data[k])
		}
	}
}

// There is no Knative networking layer and no Route (ADR-0108): setting an
// ingress class would make Knative wait for an Ingress controller, and
// config-gc is left at its default because it never touches Route-less Revisions.
func TestDeployKnative_HasNoNetworkLayerOrGCConfig(t *testing.T) {
	for _, f := range []string{"config-network.yaml", "config-gc.yaml"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s exists; ADR-0108 leaves it at the Knative default", f)
		}
	}
}

// One autoscaler takes every Function down with its node, so an installation on several nodes asks for
// more; the budgets must then still let a node be drained.
func TestApplyRunsMoreThanOneOfEachComponentWhenAsked(t *testing.T) {
	for replicas, want := range map[string][]string{
		"":  nil,
		"2": {`patch hpa activator`, `patch hpa webhook`, `"minReplicas":2`, `patch pdb activator-pdb`, `"minAvailable":1`, `scale deploy autoscaler controller --replicas=2`},
	} {
		dir := t.TempDir()
		log := filepath.Join(dir, "calls")
		stub := "#!/bin/sh\necho \"$*\" >>" + log + "\n"
		if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("bash", "apply.sh")
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "KNATIVE_REPLICAS="+replicas)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		calls, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want {
			if !strings.Contains(string(calls), w) {
				t.Errorf("replicas %q: no %q in\n%s", replicas, w, calls)
			}
		}
		if want == nil && (strings.Contains(string(calls), " scale ") || strings.Contains(string(calls), " patch ")) {
			t.Errorf("the default changes the upstream replicas:\n%s", calls)
		}
	}
}
