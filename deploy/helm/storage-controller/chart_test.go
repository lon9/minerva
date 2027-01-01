// Package storagecontrollerchart holds the Helm chart that deploys
// storage-controller (the Bucket reconciler that makes each SeaweedFS bucket
// exist and purges it after the grace period, ADR-0072) into the Platform
// cluster and a test that guards its required wiring: the single replica, the
// SeaweedFS credentials, the internal usage listener, the notification sender
// and the least-privilege RBAC.
package storagecontrollerchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/storage-controller",
	"image.tag":                      "v0.0.1",
}

// hydraSets is storage-controller's trusted ServiceAccount. It is the same
// identity storage-admin uses, and it is needed only when notification sending is on.
var hydraSets = map[string]string{
	"hydra.tokenURL":             "https://platform.example.com/oauth2/token",
	"hydra.clientID":             "storage-admin",
	"hydra.clientSecretRef.name": "storage-admin-hydra",
	"hydra.clientSecretRef.key":  "client-secret",
}

type secretKeyRef struct {
	Name string `yaml:"name"`
	Key  string `yaml:"key"`
}

type envVar struct {
	Name      string `yaml:"name"`
	Value     string `yaml:"value"`
	ValueFrom *struct {
		SecretKeyRef *secretKeyRef `yaml:"secretKeyRef"`
	} `yaml:"valueFrom"`
}

type container struct {
	Image           string   `yaml:"image"`
	Env             []envVar `yaml:"env"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
		ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
}

type podSpec struct {
	ServiceAccountName string `yaml:"serviceAccountName"`
	SecurityContext    struct {
		RunAsNonRoot *bool `yaml:"runAsNonRoot"`
	} `yaml:"securityContext"`
	Volumes    []any       `yaml:"volumes"`
	Containers []container `yaml:"containers"`
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []map[string]any `yaml:"rules"`
	Spec  struct {
		Replicas    int `yaml:"replicas"`
		PodSelector struct {
			MatchLabels map[string]string `yaml:"matchLabels"`
		} `yaml:"podSelector"`
		PolicyTypes []string `yaml:"policyTypes"`
		Ingress     []struct {
			From []struct {
				NamespaceSelector struct {
					MatchLabels map[string]string `yaml:"matchLabels"`
				} `yaml:"namespaceSelector"`
			} `yaml:"from"`
			Ports []struct {
				Port string `yaml:"port"`
			} `yaml:"ports"`
		} `yaml:"ingress"`
		Ports []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec podSpec `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "storage-controller", ".", "--namespace", "paas-system"}
	for k, v := range sets {
		args = append(args, "--set", k+"="+v)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stderr.String(), err
	}
	return stdout.String(), nil
}

// setsWith returns the required values plus the given extras.
func setsWith(extra ...map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range requiredSets {
		out[k] = v
	}
	for _, m := range extra {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func render(t *testing.T, sets map[string]string) []k8sObject {
	t.Helper()
	out, err := helmTemplate(sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	return parse(t, out)
}

func parse(t *testing.T, out string) []k8sObject {
	t.Helper()
	var objs []k8sObject
	for _, doc := range strings.Split(out, "\n---") {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var o k8sObject
		if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
			t.Fatalf("unmarshal %q: %v", doc, err)
		}
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs
}

func find(t *testing.T, objs []k8sObject, kind string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind {
			return o
		}
	}
	t.Fatalf("no %s rendered", kind)
	return k8sObject{}
}

func deploymentContainer(t *testing.T, sets map[string]string) container {
	t.Helper()
	return find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0]
}

func envMap(c container) map[string]string {
	env := map[string]string{}
	for _, e := range c.Env {
		env[e.Name] = e.Value
	}
	return env
}

func secretRef(c container, name string) string {
	for _, e := range c.Env {
		if e.Name == name && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			return e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	return ""
}

func assertRequiredFailure(t *testing.T, sets map[string]string, what string) {
	t.Helper()
	out, err := helmTemplate(sets)
	if err == nil {
		t.Fatalf("rendered without %s; storage-controller would refuse to start or reconcile", what)
	}
	if !strings.Contains(out, "required") {
		t.Errorf("error does not explain the missing value: %s", out)
	}
}

func TestFailsWithoutEachRequiredValue(t *testing.T) {
	for key := range requiredSets {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := setsWith()
			delete(sets, key)

			// Act / Assert
			assertRequiredFailure(t, sets, key)
		})
	}
}

func TestRunsASingleNonRootReplica(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, setsWith()), "Deployment")
	spec := dep.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	// The manager runs without leader election, so a second replica would
	// reconcile the same Buckets (and purge the same buckets) concurrently.
	if dep.Spec.Replicas != 1 {
		t.Errorf("replicas = %d, want 1", dep.Spec.Replicas)
	}
	if spec.ServiceAccountName != "storage-controller" {
		t.Errorf("serviceAccountName = %q", spec.ServiceAccountName)
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
	if c.Image != "registry.example/minerva/storage-controller:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesMetricsAndTheInternalUsageListener(t *testing.T) {
	// Arrange / Act
	objs := render(t, setsWith())
	svc := find(t, objs, "Service")
	env := envMap(deploymentContainer(t, setsWith()))

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	if got["metrics"] != 9093 || got["usage"] != 8122 || len(got) != 2 {
		t.Errorf("ports = %v, want metrics=9093 usage=8122", got)
	}
	if env["STORAGE_CONTROLLER_METRICS_ADDR"] != ":9093" || env["STORAGE_CONTROLLER_USAGE_HTTP_ADDR"] != ":8122" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["STORAGE_CONTROLLER_METRICS_ADDR"], env["STORAGE_CONTROLLER_USAGE_HTTP_ADDR"])
	}
}

// SeaweedFS's endpoint and keys come from the StorageCell and its Secret (ADR-0148, read through
// the Kubernetes API), so no environment variable carries them.
func TestSeaweedFSSettingsAreNotPassedAsEnvironment(t *testing.T) {
	// Arrange / Act
	env := envMap(deploymentContainer(t, setsWith()))

	// Assert
	for name := range env {
		if strings.HasPrefix(name, "STORAGE_CONTROLLER_S3_") {
			t.Errorf("%s is set; the cell's StorageCell and Secret replace it", name)
		}
	}
}

func TestHydraClientIsRequiredOnlyWhenNotificationIsOn(t *testing.T) {
	t.Run("worker without hydra", func(t *testing.T) {
		assertRequiredFailure(t, setsWith(map[string]string{"notification.workerAddr": "notification-worker.paas-system:9097"}), "the Hydra client for notification")
	})
	t.Run("off by default", func(t *testing.T) {
		if _, err := helmTemplate(setsWith()); err != nil {
			t.Errorf("the Hydra client must not be demanded when nothing sends: %v", err)
		}
	})
	t.Run("on with credentials", func(t *testing.T) {
		// Arrange
		sets := setsWith(hydraSets, map[string]string{
			"notification.workerAddr":    "notification-worker.paas-system:9097",
			"notification.sourceService": "storage",
		})

		// Act
		c := deploymentContainer(t, sets)
		env := envMap(c)

		// Assert: the sender reads these names from the STORAGE_CONTROLLER prefix.
		if env["STORAGE_CONTROLLER_NOTIFICATION_WORKER_ADDR"] != "notification-worker.paas-system:9097" ||
			env["STORAGE_CONTROLLER_NOTIFICATION_SOURCE_SERVICE"] != "storage" ||
			env["STORAGE_CONTROLLER_HYDRA_TOKEN_URL"] != "https://platform.example.com/oauth2/token" ||
			env["STORAGE_CONTROLLER_HYDRA_CLIENT_ID"] != "storage-admin" {
			t.Errorf("notification env = %v", env)
		}
		if got := secretRef(c, "STORAGE_CONTROLLER_HYDRA_CLIENT_SECRET"); got != "storage-admin-hydra/client-secret" {
			t.Errorf("client secret must come from a secretKeyRef, got %q", got)
		}
	})
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"STORAGE_CONTROLLER_DELETION_GRACE_PERIOD", "STORAGE_CONTROLLER_NOTIFICATION_WORKER_ADDR",
		"STORAGE_CONTROLLER_NOTIFICATION_SOURCE_SERVICE", "STORAGE_CONTROLLER_HYDRA_TOKEN_URL",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	t.Run("unset", func(t *testing.T) {
		env := envMap(deploymentContainer(t, setsWith()))
		for _, name := range optional {
			if _, ok := env[name]; ok {
				t.Errorf("%s is set by default; the process default must apply", name)
			}
		}
	})
	t.Run("set", func(t *testing.T) {
		sets := setsWith(hydraSets, map[string]string{
			"config.deletionGracePeriod": "168h",
			"notification.workerAddr":    "notification-worker.paas-system:9097",
			"notification.sourceService": "storage",
			"otlpEndpoint":               "http://otel-collector:4318",
		})
		env := envMap(deploymentContainer(t, sets))
		if env["STORAGE_CONTROLLER_DELETION_GRACE_PERIOD"] != "168h" {
			t.Errorf("grace period = %q", env["STORAGE_CONTROLLER_DELETION_GRACE_PERIOD"])
		}
		if env["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://otel-collector:4318" {
			t.Errorf("OTLP endpoint = %q", env["OTEL_EXPORTER_OTLP_ENDPOINT"])
		}
	})
}

func TestNoNodeAgentSocketIsMountedBecauseTheControllerMakesNoAuthzCalls(t *testing.T) {
	spec := find(t, render(t, setsWith()), "Deployment").Spec.Template.Spec
	if _, ok := envMap(spec.Containers[0])["IAM_NODEAGENT_SOCKET_PATH"]; ok {
		t.Error("IAM_NODEAGENT_SOCKET_PATH must not be set: the controller calls no IAM")
	}
	if len(spec.Volumes) != 0 {
		t.Errorf("volumes = %v, want none", spec.Volumes)
	}
}

func TestNetworkPolicyAdmitsTraefikOnUsageAndPrometheusOnMetricsOnly(t *testing.T) {
	// Arrange
	sets := setsWith(map[string]string{
		"networkPolicy.traefikNamespace":    "traefik",
		"networkPolicy.prometheusNamespace": "monitoring",
	})

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "storage-controller" {
		t.Errorf("podSelector = %v, want app=storage-controller", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress", np.Spec.PolicyTypes)
	}
	got := map[string]string{}
	for _, rule := range np.Spec.Ingress {
		var ports []string
		for _, p := range rule.Ports {
			ports = append(ports, p.Port)
		}
		got[rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]] = strings.Join(ports, ",")
	}
	want := map[string]string{"traefik": "usage", "monitoring": "metrics"}
	for ns, ports := range want {
		if got[ns] != ports {
			t.Errorf("namespace %s admitted on %q, want %q", ns, got[ns], ports)
		}
	}
	if len(got) != len(want) {
		t.Errorf("admitted namespaces = %v, want exactly %v", got, want)
	}
}

func TestPodsCarryTheStandardNameLabel(t *testing.T) {
	labels := find(t, render(t, requiredSets), "Deployment").Spec.Template.Metadata.Labels
	if labels["app.kubernetes.io/name"] != "storage-controller" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=storage-controller", labels)
	}
}

func TestNetworkPolicyRequiresTheTraefikNamespace(t *testing.T) {
	// Arrange: every required value except the Traefik namespace.
	sets := map[string]string{}
	for k, v := range requiredSets {
		if k != "networkPolicy.traefikNamespace" {
			sets[k] = v
		}
	}

	// Act
	out, err := helmTemplate(sets)

	// Assert: the service trusts X-Minerva-Principal-* headers, so a release
	// without the policy that restricts who can send them must not render.
	if err == nil {
		t.Fatal("helm template succeeded without networkPolicy.traefikNamespace")
	}
	if !strings.Contains(out, "networkPolicy.traefikNamespace is required") {
		t.Errorf("error does not name networkPolicy.traefikNamespace:\n%s", out)
	}
}

// A Bucket of a cell that does not answer holds a worker for the whole call timeout, so one
// worker would mark the cell's Buckets one by one and hold back every other cell's.
func TestBucketReconcileConcurrencyDefaultsToEight(t *testing.T) {
	// Arrange / Act
	env := envMap(deploymentContainer(t, setsWith()))

	// Assert
	if env["RECONCILE_CONCURRENCY_BUCKET"] != "8" {
		t.Errorf("RECONCILE_CONCURRENCY_BUCKET = %q, want 8", env["RECONCILE_CONCURRENCY_BUCKET"])
	}
	if _, ok := env["RECONCILE_CONCURRENCY"]; ok {
		t.Error("RECONCILE_CONCURRENCY must be absent when reconcileConcurrency.all is unset")
	}
}

func TestReconcileConcurrencyCanBeOverridden(t *testing.T) {
	// Arrange / Act
	env := envMap(deploymentContainer(t, setsWith(map[string]string{
		"reconcileConcurrency.all":    "4",
		"reconcileConcurrency.bucket": "2",
	})))

	// Assert
	if env["RECONCILE_CONCURRENCY"] != "4" {
		t.Errorf("RECONCILE_CONCURRENCY = %q, want 4", env["RECONCILE_CONCURRENCY"])
	}
	if env["RECONCILE_CONCURRENCY_BUCKET"] != "2" {
		t.Errorf("RECONCILE_CONCURRENCY_BUCKET = %q, want 2", env["RECONCILE_CONCURRENCY_BUCKET"])
	}
}
