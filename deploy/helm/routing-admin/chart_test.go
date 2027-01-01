// Package routingadminchart holds the Helm chart that deploys routing-admin
// into the Platform cluster (ADR-0097) and a test that guards its required
// wiring.
package routingadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helm/internal/tokenassert"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace":   "traefik",
	"image.repository":                 "registry.example/minerva/routing-admin",
	"image.tag":                        "v0.0.1",
	"jwt.jwksURL":                      "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                       "https://platform.example.com/",
	"jwt.audience":                     "minerva-gateway",
	"config.databaseURLSecretRef.name": "routing-db",
	"config.databaseURLSecretRef.key":  "url",
	"config.iamPlatformAdminAddr":      "https://platform-internal.example.com",
	"config.projectAddr":               "https://platform.example.com",
	"config.appsBaseDomain":            "apps.example.com",
	"config.dnsResolvers":              "{1.1.1.1:53,8.8.8.8:53}",
	"hydra.tokenURL":                   "https://platform.example.com/oauth2/token",
	"hydra.clientID":                   "routing-admin",
	"hydra.clientSecretRef.name":       "routing-admin-hydra",
	"hydra.clientSecretRef.key":        "client-secret",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []any `yaml:"rules"`
	Spec  struct {
		Ports []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template struct {
			Spec struct {
				ServiceAccountName string `yaml:"serviceAccountName"`
				SecurityContext    struct {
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
				Containers []struct {
					Image string `yaml:"image"`
					Env   []struct {
						Name      string `yaml:"name"`
						Value     string `yaml:"value"`
						ValueFrom *struct {
							SecretKeyRef *struct {
								Name string `yaml:"name"`
								Key  string `yaml:"key"`
							} `yaml:"secretKeyRef"`
						} `yaml:"valueFrom"`
					} `yaml:"env"`
					VolumeMounts []struct {
						Name      string `yaml:"name"`
						MountPath string `yaml:"mountPath"`
						ReadOnly  bool   `yaml:"readOnly"`
					} `yaml:"volumeMounts"`
					SecurityContext struct {
						AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
						ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
					} `yaml:"securityContext"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "routing-admin", ".", "--namespace", "paas-system"}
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

func baseSets() map[string]string {
	out := make(map[string]string, len(requiredSets))
	for k, v := range requiredSets {
		out[k] = v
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

func envMap(o k8sObject) map[string]string {
	env := map[string]string{}
	for _, e := range o.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	return env
}

func secretRef(dep k8sObject, name string) string {
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == name && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			return e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	return ""
}

func TestFailsWithoutEachRequiredValue(t *testing.T) {
	for key := range requiredSets {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := baseSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s; routing-admin would refuse to start", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if spec.ServiceAccountName != "routing-admin" {
		t.Errorf("serviceAccountName = %q, want routing-admin", spec.ServiceAccountName)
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
}

func TestServiceExposesBothListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment"))

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	if got["http"] != 8111 || got["svc-operator"] != 8112 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=8111 svc-operator=8112", got)
	}
	if env["ROUTING_ADMIN_HTTP_ADDR"] != ":8111" || env["ROUTING_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8112" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["ROUTING_ADMIN_HTTP_ADDR"], env["ROUTING_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRequiredConfigAndSecretsReachTheProcess(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")
	env := envMap(dep)

	// Assert
	for name, want := range map[string]string{
		"ROUTING_ADMIN_PROJECT_ADDR":    "https://platform.example.com",
		"PLATFORM_APPS_BASE_DOMAIN":     "apps.example.com",
		"ROUTING_DNS_RESOLVERS":         "1.1.1.1:53,8.8.8.8:53",
		"ROUTING_ADMIN_HYDRA_TOKEN_URL": "https://platform.example.com/oauth2/token",
		"ROUTING_ADMIN_HYDRA_CLIENT_ID": "routing-admin",
		"IAM_NODEAGENT_SOCKET_PATH":     "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(dep, "ROUTING_ADMIN_HYDRA_CLIENT_SECRET"); got != "routing-admin-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", got)
	}
	if got := secretRef(dep, "ROUTING_ADMIN_DATABASE_URL"); got != "routing-db/url" {
		t.Errorf("database URL carries a password and must come from a secretKeyRef, got %q", got)
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.paas-system:9090"
	sets["notification.workerAddr"] = "notification-worker.paas-system:9097"
	sets["config.reservedDomains"] = "{login.example.com}"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	for _, name := range []string{"ROUTING_ADMIN_AUDIT_WRITER_ADDR", "ROUTING_ADMIN_NOTIFICATION_WORKER_ADDR", "ROUTING_RESERVED_DOMAINS", "PLATFORM_KUBE_CLUSTERS_DIR"} {
		if _, ok := off[name]; ok {
			t.Errorf("%s must be absent by default", name)
		}
	}
	if on["ROUTING_ADMIN_AUDIT_WRITER_ADDR"] != "audit-writer.paas-system:9090" ||
		on["ROUTING_ADMIN_NOTIFICATION_WORKER_ADDR"] != "notification-worker.paas-system:9097" ||
		on["ROUTING_RESERVED_DOMAINS"] != "login.example.com" {
		t.Errorf("optional settings did not reach the process: %v", on)
	}
}

func TestKubeClustersMountTheSecretAsADirectory(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["kubeClusters.secretName"] = "workload-kubeconfigs"

	// Act
	got := envMap(find(t, render(t, sets), "Deployment"))["PLATFORM_KUBE_CLUSTERS_DIR"]

	// Assert
	if want := "/etc/minerva/kubeconfigs"; got != want {
		t.Errorf("PLATFORM_KUBE_CLUSTERS_DIR = %q, want %q", got, want)
	}
	sets["kubeClusters.tokenClusterIDs[0]"] = "c1"
	delete(sets, "kubeClusters.secretName")
	if out, err := helmTemplate(sets); err == nil {
		t.Fatalf("rendered clusters without a kubeconfig Secret\n%s", out)
	}
}

func TestMountsTheNodeAgentSocketDirectoryReadOnly(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec

	// Assert
	var ro bool
	for _, m := range spec.Containers[0].VolumeMounts {
		if m.MountPath == "/var/run/minerva" {
			ro = m.ReadOnly
		}
	}
	if !ro {
		t.Error("the socket directory must be mounted read-only; only the Node Agent creates it")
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

func TestNetworkPolicyAdmitsTraefikOnBothListenersAndPrometheus(t *testing.T) {
	// Arrange
	sets := map[string]string{"networkPolicy.prometheusNamespace": "monitoring"}
	for k, v := range requiredSets {
		sets[k] = v
	}

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"kubernetes.io/metadata.name: \"traefik\"", "port: http", "port: svc-operator", "kubernetes.io/metadata.name: \"monitoring\""} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered output lacks %q", want)
		}
	}
}

// The internal listeners re-verify the caller's token (ADR-0141, IMP-69), so
// the process needs the verifier settings; the audience is the gateway's.
func TestStatusListenerVerifierSettingsReachTheProcess(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	flat := strings.Join(strings.Fields(out), " ")
	for name, v := range map[string]string{
		"ROUTING_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"ROUTING_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"ROUTING_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}

func TestEachWorkloadClusterGetsATokenOfItsOwnAudience(t *testing.T) {
	tokenassert.PerCluster(t, baseSets(), helmTemplate)
}
