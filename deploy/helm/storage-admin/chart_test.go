// Package storageadminchart holds the Helm chart that deploys storage-admin
// (Storage Service, docs/design/storage-service-design.md) into the Platform cluster
// and a test that guards its required wiring: the public and internal
// listeners, the trusted-system Hydra client, the cell-based SeaweedFS settings,
// and the opt-in NetworkPolicy.
package storageadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/storage-admin",
	"image.tag":                      "v0.0.1",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
}

// hydraSets is storage-admin's own trusted ServiceAccount. It is needed only
// once audit or notification sending is on.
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
	Image string   `yaml:"image"`
	Env   []envVar `yaml:"env"`
	// VolumeMounts is decoded for the socket-directory check.
	VolumeMounts []struct {
		Name      string `yaml:"name"`
		MountPath string `yaml:"mountPath"`
		ReadOnly  bool   `yaml:"readOnly"`
	} `yaml:"volumeMounts"`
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
	Volumes []struct {
		Name     string `yaml:"name"`
		HostPath *struct {
			Path string `yaml:"path"`
		} `yaml:"hostPath"`
	} `yaml:"volumes"`
	Containers []container `yaml:"containers"`
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []any `yaml:"rules"`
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
	args := []string{"template", "storage-admin", ".", "--namespace", "paas-system"}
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
		t.Fatalf("rendered without %s; storage-admin would refuse to start or lose a feature", what)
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

func TestHydraClientIsRequiredOnlyWhenAuditOrNotificationIsOn(t *testing.T) {
	t.Run("audit writer without hydra", func(t *testing.T) {
		assertRequiredFailure(t, setsWith(map[string]string{"audit.writerAddr": "audit-writer.paas-system:9097"}), "the Hydra client for audit")
	})
	t.Run("notification worker without hydra", func(t *testing.T) {
		assertRequiredFailure(t, setsWith(map[string]string{"notification.workerAddr": "notification-worker.paas-system:9097"}), "the Hydra client for notification")
	})
	t.Run("off by default", func(t *testing.T) {
		if _, err := helmTemplate(setsWith()); err != nil {
			t.Errorf("the Hydra client must not be demanded when nothing sends: %v", err)
		}
	})
}

// The STS gateway, its keys and the public S3 endpoint come from the StorageCell and its Secret
// (ADR-0148), so no environment variable carries them.
func TestSeaweedFSSettingsAreNotPassedAsEnvironment(t *testing.T) {
	env := envMap(deploymentContainer(t, setsWith(hydraSets, map[string]string{"global.storage.internalS3Endpoint": "http://seaweedfs-s3:8333"})))

	for name := range env {
		if strings.HasPrefix(name, "STORAGE_ADMIN_STS_") || name == "STORAGE_ADMIN_PUBLIC_S3_ENDPOINT" {
			t.Errorf("%s is set; the cell's StorageCell and Secret replace it", name)
		}
	}
}

func TestRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, setsWith()), "Deployment").Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
	if c.Image != "registry.example/minerva/storage-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
	if spec.ServiceAccountName != "storage-admin" {
		t.Errorf("serviceAccountName = %q", spec.ServiceAccountName)
	}
}

func TestServiceExposesBothListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, setsWith())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	// The internal listener carries StoragePlatformAdminService and
	// ServiceOperatorService; it is a separate Service port so that a route to
	// the public entryPoint cannot pick it up by accident.
	if got["http"] != 80 || got["svc-operator"] != 8102 || len(got) != 2 {
		t.Errorf("ports = %v, want http=80 svc-operator=8102", got)
	}
	if env["STORAGE_ADMIN_HTTP_ADDR"] != ":8101" || env["STORAGE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8102" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["STORAGE_ADMIN_HTTP_ADDR"], env["STORAGE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRunsTwoReplicas(t *testing.T) {
	if got := find(t, render(t, setsWith()), "Deployment").Spec.Replicas; got != 2 {
		t.Errorf("replicas = %d, want 2", got)
	}
}

func TestSocketDirectoryIsMountedReadOnly(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, setsWith()), "Deployment").Spec.Template.Spec
	env := envMap(spec.Containers[0])

	// Assert
	if env["IAM_NODEAGENT_SOCKET_PATH"] != "/var/run/minerva/authz.sock" {
		t.Errorf("IAM_NODEAGENT_SOCKET_PATH = %q", env["IAM_NODEAGENT_SOCKET_PATH"])
	}
	var hostPath string
	for _, v := range spec.Volumes {
		if v.Name == "authz-socket-dir" && v.HostPath != nil {
			hostPath = v.HostPath.Path
		}
	}
	if hostPath != "/var/run/minerva" {
		t.Errorf("authz socket hostPath = %q, want /var/run/minerva", hostPath)
	}
	for _, m := range spec.Containers[0].VolumeMounts {
		if m.Name == "authz-socket-dir" && m.MountPath == "/var/run/minerva" && m.ReadOnly {
			return
		}
	}
	t.Error("the socket directory must be mounted read-only at /var/run/minerva")
}

func TestSecretsReachTheProcessOnlyThroughSecretRefs(t *testing.T) {
	// Arrange
	sets := setsWith(hydraSets, map[string]string{"audit.writerAddr": "audit-writer.paas-system:9097"})

	// Act
	c := deploymentContainer(t, sets)

	// Assert
	for name, want := range map[string]string{
		"STORAGE_ADMIN_HYDRA_CLIENT_SECRET": "storage-admin-hydra/client-secret",
	} {
		if got := secretRef(c, name); got != want {
			t.Errorf("%s must come from secretKeyRef %s, got %q", name, want, got)
		}
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"STORAGE_ADMIN_AUTHZ_FALLBACK_ADDR", "STORAGE_ADMIN_AUDIT_WRITER_ADDR",
		"STORAGE_ADMIN_AUDIT_SOURCE_SERVICE", "STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR",
		"STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE", "STORAGE_ADMIN_STS_ENDPOINT",
		"STORAGE_ADMIN_STS_ROLE_ARN", "STORAGE_ADMIN_PUBLIC_S3_ENDPOINT",
		"STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT", "STORAGE_ADMIN_SHUTDOWN_TIMEOUT",
		"STORAGE_ADMIN_HYDRA_TOKEN_URL", "OTEL_EXPORTER_OTLP_ENDPOINT",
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
			"audit.writerAddr":            "audit-writer.paas-system:9097",
			"audit.sourceService":         "storage",
			"notification.workerAddr":     "notification-worker.paas-system:9097",
			"notification.sourceService":  "storage",
			"authz.fallbackAddr":          "iam-authz.paas-system:9095",
			"config.maxBucketsPerProject": "500",
			"config.shutdownTimeout":      "30s",
			"otlpEndpoint":                "http://otel-collector:4318",
		})
		env := envMap(deploymentContainer(t, sets))
		for name, want := range map[string]string{
			"STORAGE_ADMIN_AUDIT_WRITER_ADDR":           "audit-writer.paas-system:9097",
			"STORAGE_ADMIN_AUDIT_SOURCE_SERVICE":        "storage",
			"STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR":    "notification-worker.paas-system:9097",
			"STORAGE_ADMIN_NOTIFICATION_SOURCE_SERVICE": "storage",
			"STORAGE_ADMIN_AUTHZ_FALLBACK_ADDR":         "iam-authz.paas-system:9095",
			"STORAGE_ADMIN_MAX_BUCKETS_PER_PROJECT":     "500",
			"STORAGE_ADMIN_SHUTDOWN_TIMEOUT":            "30s",
			"STORAGE_ADMIN_HYDRA_TOKEN_URL":             "https://platform.example.com/oauth2/token",
			"STORAGE_ADMIN_HYDRA_CLIENT_ID":             "storage-admin",
			"OTEL_EXPORTER_OTLP_ENDPOINT":               "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}

func TestNetworkPolicyAdmitsTraefikOnBothListenersPrometheusOnTheScrapePortAndDirectCallers(t *testing.T) {
	// Arrange
	sets := setsWith(map[string]string{
		"networkPolicy.traefikNamespace":           "traefik",
		"networkPolicy.prometheusNamespace":        "monitoring",
		"networkPolicy.platformAdminNamespaces[0]": "registry",
	})

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "storage-admin" {
		t.Errorf("podSelector = %v, want app=storage-admin", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress", np.Spec.PolicyTypes)
	}
	got := map[string]string{}
	for _, rule := range np.Spec.Ingress {
		if len(rule.From) != 1 {
			t.Fatalf("ingress rule = %+v, want one source each", rule)
		}
		var ports []string
		for _, p := range rule.Ports {
			ports = append(ports, p.Port)
		}
		got[rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]] = strings.Join(ports, ",")
	}
	want := map[string]string{
		"traefik":    "http,svc-operator",
		"monitoring": "http",
		"registry":   "svc-operator",
	}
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
	if labels["app.kubernetes.io/name"] != "storage-admin" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=storage-admin", labels)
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

// The internal listener re-verifies the caller's token (ADR-0141, IMP-69), so
// the process needs the verifier settings; the audience is the gateway's.
func TestStatusListenerVerifierSettingsReachTheProcess(t *testing.T) {
	env := envMap(deploymentContainer(t, setsWith()))
	want := map[string]string{
		"STORAGE_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"STORAGE_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"STORAGE_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	}
	for name, v := range want {
		if got := env[name]; got != v {
			t.Errorf("%s = %q, want %q", name, got, v)
		}
	}
}
