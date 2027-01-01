// Package registryadminchart holds the Helm chart that deploys registry-admin
// (Container Registry, docs/design/container-registry-design.md) into the Platform
// cluster and a test that guards its required wiring: the three listeners and
// their Traefik routes, the token signing key, the zot and JWT settings, the
// trusted-system Hydra client and the opt-in NetworkPolicy.
package registryadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/registry-admin",
	"image.tag":                      "v0.0.1",
	"zot.url":                        "http://zot.registry.svc.cluster.local:5000",
	"token.service":                  "registry.minerva.example",
	"token.realm":                    "https://registry.minerva.example/token",
	"signingKeySecretRef.name":       "registry-token-key",
	"signingKeySecretRef.key":        "signing-key.pem",
	"hydra.publicURL":                "https://platform.example.com",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
}

// hydraSets is registry-admin's own trusted ServiceAccount. It is needed when
// audit recording, StoragePlatformAdminService (zot's bucket) or the kubelet
// pull path is on: each of them dials a service as this identity.
var hydraSets = map[string]string{
	"hydra.tokenURL":             "https://platform.example.com/oauth2/token",
	"hydra.clientID":             "registry-service",
	"hydra.clientSecretRef.name": "registry-admin-hydra",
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
	Image        string   `yaml:"image"`
	Env          []envVar `yaml:"env"`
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
	ServiceAccountName           string `yaml:"serviceAccountName"`
	AutomountServiceAccountToken *bool  `yaml:"automountServiceAccountToken"`
	SecurityContext              struct {
		RunAsNonRoot *bool `yaml:"runAsNonRoot"`
	} `yaml:"securityContext"`
	Volumes []struct {
		Name   string `yaml:"name"`
		Secret *struct {
			SecretName string `yaml:"secretName"`
		} `yaml:"secret"`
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
	Spec struct {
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
	args := []string{"template", "registry-admin", ".", "--namespace", "paas-system"}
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

func has(objs []k8sObject, kind string) bool {
	for _, o := range objs {
		if o.Kind == kind {
			return true
		}
	}
	return false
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
		t.Fatalf("rendered without %s; registry-admin would refuse to start or fail every login", what)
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

func TestHydraClientIsRequiredOnlyWhenSomethingUsesIt(t *testing.T) {
	t.Run("audit writer without hydra", func(t *testing.T) {
		assertRequiredFailure(t, setsWith(map[string]string{"audit.writerAddr": "audit-writer.paas-system:9097"}), "the Hydra client for audit")
	})
	t.Run("storage platform admin without hydra", func(t *testing.T) {
		assertRequiredFailure(t, setsWith(map[string]string{"storage.platformAdminAddr": "storage-admin.storage.svc:8102"}), "the Hydra client for zot's bucket")
	})
	t.Run("application platform without hydra", func(t *testing.T) {
		assertRequiredFailure(t, setsWith(map[string]string{"application.platformAddr": "traefik-internal.traefik.svc:8001"}), "the Hydra client for the image-in-use check")
	})
	t.Run("iam platform admin without hydra", func(t *testing.T) {
		assertRequiredFailure(t, setsWith(map[string]string{"iam.platformAdminAddr": "iam-admin.paas-system:8083"}), "the Hydra client for the kubelet path")
	})
	t.Run("off by default", func(t *testing.T) {
		if _, err := helmTemplate(setsWith()); err != nil {
			t.Errorf("the Hydra client must not be demanded when nothing uses it: %v", err)
		}
	})
}

func TestRunsNonRootWithReadOnlyRootFilesystemAndNoKubernetesAPI(t *testing.T) {
	// Arrange / Act
	objs := render(t, setsWith())
	spec := find(t, objs, "Deployment").Spec.Template.Spec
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
	if c.Image != "registry.example/minerva/registry-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
	// registry-admin makes no Kubernetes API calls (no kubeclient), so it needs
	// no RBAC and no mounted token.
	if has(objs, "ClusterRole") || has(objs, "Role") {
		t.Error("registry-admin must not render RBAC: it never calls the Kubernetes API")
	}
	if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
		t.Error("the ServiceAccount token must not be mounted")
	}
}

func TestServiceExposesTheThreeListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, setsWith())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	// token: the docker token endpoint behind Traefik's registry-token route
	// (:8103). api: RegistryService behind the JWT ForwardAuth (:8105). operator:
	// ServiceOperatorService, UsageSourceService and /metrics, internal only (:8104).
	if got["token"] != 8103 || got["api"] != 8105 || got["operator"] != 8104 || len(got) != 3 {
		t.Errorf("ports = %v, want token=8103 api=8105 operator=8104", got)
	}
	want := map[string]string{
		"REGISTRY_ADMIN_HTTP_ADDR":                  ":8103",
		"REGISTRY_ADMIN_SERVICE_OPERATOR_HTTP_ADDR": ":8104",
		"REGISTRY_ADMIN_API_HTTP_ADDR":              ":8105",
	}
	for name, v := range want {
		if env[name] != v {
			t.Errorf("%s = %q, want %q", name, env[name], v)
		}
	}
}

func TestRunsTwoReplicas(t *testing.T) {
	if got := find(t, render(t, setsWith()), "Deployment").Spec.Replicas; got != 2 {
		t.Errorf("replicas = %d, want 2", got)
	}
}

func TestSigningKeyIsMountedReadOnlyAndItsPathReachesTheProcess(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, setsWith()), "Deployment").Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	var secretName string
	for _, v := range spec.Volumes {
		if v.Name == "signing-key" && v.Secret != nil {
			secretName = v.Secret.SecretName
		}
	}
	if secretName != "registry-token-key" {
		t.Errorf("signing key volume secret = %q, want registry-token-key", secretName)
	}
	for _, m := range c.VolumeMounts {
		if m.Name == "signing-key" && m.MountPath == "/etc/registry-admin/signing" && m.ReadOnly {
			if got := envMap(c)["REGISTRY_ADMIN_SIGNING_KEY_PATH"]; got != "/etc/registry-admin/signing/signing-key.pem" {
				t.Errorf("REGISTRY_ADMIN_SIGNING_KEY_PATH = %q", got)
			}
			return
		}
	}
	t.Error("the signing key must be mounted read-only at /etc/registry-admin/signing")
}

func TestSecretsReachTheProcessOnlyThroughSecretRefs(t *testing.T) {
	// Arrange
	sets := setsWith(hydraSets, map[string]string{"audit.writerAddr": "audit-writer.paas-system:9097"})

	// Act
	c := deploymentContainer(t, sets)

	// Assert
	if got := secretRef(c, "REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"); got != "registry-admin-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", got)
	}
	if v := envMap(c)["REGISTRY_ADMIN_HYDRA_CLIENT_SECRET"]; v != "" {
		t.Errorf("REGISTRY_ADMIN_HYDRA_CLIENT_SECRET has a literal value %q", v)
	}
}

func TestRequiredConfigReachesTheProcess(t *testing.T) {
	// Arrange / Act
	env := envMap(deploymentContainer(t, setsWith()))

	// Assert
	for name, want := range map[string]string{
		"REGISTRY_ADMIN_ZOT_URL":          "http://zot.registry.svc.cluster.local:5000",
		"REGISTRY_ADMIN_TOKEN_SERVICE":    "registry.minerva.example",
		"REGISTRY_ADMIN_TOKEN_REALM":      "https://registry.minerva.example/token",
		"REGISTRY_ADMIN_HYDRA_PUBLIC_URL": "https://platform.example.com",
		"REGISTRY_ADMIN_JWKS_URL":         "https://platform.example.com/.well-known/jwks.json",
		"REGISTRY_ADMIN_JWT_ISSUER":       "https://platform.example.com/",
		"REGISTRY_ADMIN_JWT_AUDIENCE":     "minerva-gateway",
		"IAM_NODEAGENT_SOCKET_PATH":       "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
}

func TestMountsTheNodeAgentSocketDirectoryReadOnly(t *testing.T) {
	spec := find(t, render(t, setsWith()), "Deployment").Spec.Template.Spec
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

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"REGISTRY_ADMIN_TOKEN_ISSUER", "REGISTRY_ADMIN_TOKEN_TTL", "REGISTRY_ADMIN_AUTHZ_FALLBACK_ADDR",
		"REGISTRY_ADMIN_AUDIT_WRITER_ADDR", "REGISTRY_ADMIN_AUDIT_SOURCE_SERVICE",
		"REGISTRY_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR", "REGISTRY_ADMIN_IAM_PLATFORM_ADMIN_ADDR",
		"REGISTRY_ADMIN_HYDRA_TOKEN_URL",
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
			"token.issuer":              "registry-admin",
			"token.ttl":                 "5m",
			"authz.fallbackAddr":        "iam-authz.paas-system:9095",
			"audit.writerAddr":          "audit-writer.paas-system:9097",
			"audit.sourceService":       "registry",
			"storage.platformAdminAddr": "storage-admin.storage.svc:8102",
			"iam.platformAdminAddr":     "iam-admin.paas-system:8083",
			"application.platformAddr":  "traefik-internal.traefik.svc:8001",
			"otlpEndpoint":              "http://otel-collector:4318",
		})
		c := deploymentContainer(t, sets)
		env := envMap(c)
		for name, want := range map[string]string{
			"REGISTRY_ADMIN_TOKEN_ISSUER":                "registry-admin",
			"REGISTRY_ADMIN_TOKEN_TTL":                   "5m",
			"REGISTRY_ADMIN_AUTHZ_FALLBACK_ADDR":         "iam-authz.paas-system:9095",
			"REGISTRY_ADMIN_AUDIT_WRITER_ADDR":           "audit-writer.paas-system:9097",
			"REGISTRY_ADMIN_AUDIT_SOURCE_SERVICE":        "registry",
			"REGISTRY_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR": "storage-admin.storage.svc:8102",
			"REGISTRY_ADMIN_IAM_PLATFORM_ADMIN_ADDR":     "iam-admin.paas-system:8083",
			"REGISTRY_ADMIN_APPLICATION_PLATFORM_ADDR":   "traefik-internal.traefik.svc:8001",
			"REGISTRY_ADMIN_HYDRA_TOKEN_URL":             "https://platform.example.com/oauth2/token",
			"REGISTRY_ADMIN_HYDRA_CLIENT_ID":             "registry-service",
			"OTEL_EXPORTER_OTLP_ENDPOINT":                "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}

func TestNetworkPolicyAdmitsTraefikOnAllListenersAndPrometheusOnTheInternalOne(t *testing.T) {
	// Arrange
	sets := setsWith(map[string]string{
		"networkPolicy.traefikNamespace":    "traefik",
		"networkPolicy.prometheusNamespace": "monitoring",
	})

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "registry-admin" {
		t.Errorf("podSelector = %v, want app=registry-admin", np.Spec.PodSelector.MatchLabels)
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
	// Traefik routes the token and API listeners on the public and JWT entrypoints
	// and the operator listener on the internal one; a namespace policy cannot tell
	// those apart, so it admits all three from Traefik. /metrics is on the operator
	// listener, so the scrape is admitted there only.
	want := map[string]string{"traefik": "token,api,operator", "monitoring": "operator"}
	for ns, ports := range want {
		if got[ns] != ports {
			t.Errorf("namespace %s admitted on %q, want %q", ns, got[ns], ports)
		}
	}
	if len(got) != len(want) {
		t.Errorf("admitted namespaces = %v, want exactly %v", got, want)
	}
}

func TestNetworkPolicyAdmitsTokenClientsOnTheTokenListenerOnly(t *testing.T) {
	// Arrange: build-controller fetches its push token from a pod in another namespace
	sets := setsWith(map[string]string{
		"networkPolicy.traefikNamespace":         "traefik",
		"networkPolicy.tokenClientNamespaces[0]": "build",
	})

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	var ports []string
	for _, rule := range np.Spec.Ingress {
		if rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "build" {
			continue
		}
		for _, p := range rule.Ports {
			ports = append(ports, p.Port)
		}
	}
	if strings.Join(ports, ",") != "token" {
		t.Errorf("namespace build admitted on %q, want only the token listener", strings.Join(ports, ","))
	}
}

func TestPodsCarryTheStandardNameLabel(t *testing.T) {
	labels := find(t, render(t, requiredSets), "Deployment").Spec.Template.Metadata.Labels
	if labels["app.kubernetes.io/name"] != "registry-admin" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=registry-admin", labels)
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
