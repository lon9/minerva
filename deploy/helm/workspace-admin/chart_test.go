// Package workspaceadminchart holds the Helm chart that deploys workspace-admin
// into the Platform cluster (ADR-0097: admin-tier processes run once, in the
// Platform cluster, and reach every workload cluster through
// PLATFORM_KUBE_CLUSTERS_DIR) and a test that guards its required wiring and that
// its RBAC has not drifted from deploy/helm/workload-rbac/templates/workspace.yaml.
package workspaceadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helm/internal/tokenassert"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/workspace-admin",
	"image.tag":                      "v0.0.1",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
	"config.iamPlatformAdminAddr":    "iam-admin.paas-system:9096",
	"config.projectAddr":             "https://platform.example.com",
	"hydra.tokenURL":                 "https://platform.example.com/oauth2/token",
	"hydra.clientID":                 "workspace-admin",
	"hydra.clientSecretRef.name":     "workspace-admin-hydra",
	"hydra.clientSecretRef.key":      "client-secret",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []any `yaml:"rules"`
	Spec  struct {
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
	args := []string{"template", "workspace-admin", ".", "--namespace", "paas-system"}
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
				t.Fatalf("rendered without %s; workspace-admin would refuse to start", key)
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
	if spec.ServiceAccountName != "workspace-admin" {
		t.Errorf("serviceAccountName = %q, want workspace-admin", spec.ServiceAccountName)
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
	if c.Image != "registry.example/minerva/workspace-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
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
	// Port names are capped at 15 characters by the API server, so
	// "service-operator" (16) cannot be used.
	if got["http"] != 8132 || got["svc-operator"] != 8133 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=8132 svc-operator=8133", got)
	}
	if env["WORKSPACE_ADMIN_HTTP_ADDR"] != ":8132" || env["WORKSPACE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8133" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["WORKSPACE_ADMIN_HTTP_ADDR"], env["WORKSPACE_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRequiredConfigAndHydraSecretReachTheProcess(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")
	env := envMap(dep)

	// Assert
	for name, want := range map[string]string{
		"WORKSPACE_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "iam-admin.paas-system:9096",
		"WORKSPACE_ADMIN_PROJECT_ADDR":            "https://platform.example.com",
		"WORKSPACE_ADMIN_HYDRA_TOKEN_URL":         "https://platform.example.com/oauth2/token",
		"WORKSPACE_ADMIN_HYDRA_CLIENT_ID":         "workspace-admin",
		"IAM_NODEAGENT_SOCKET_PATH":               "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	var secret string
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "WORKSPACE_ADMIN_HYDRA_CLIENT_SECRET" && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			secret = e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	if secret != "workspace-admin-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", secret)
	}
}

func TestMountsTheNodeAgentSocketDirectoryReadOnly(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec

	// Assert
	var mounted bool
	for _, m := range spec.Containers[0].VolumeMounts {
		if m.MountPath == "/var/run/minerva" {
			mounted = m.ReadOnly
		}
	}
	if !mounted {
		t.Error("the node agent socket directory must be mounted read-only")
	}
	var hostPath string
	for _, v := range spec.Volumes {
		if v.HostPath != nil {
			hostPath = v.HostPath.Path
		}
	}
	if hostPath != "/var/run/minerva" {
		t.Errorf("hostPath = %q, want /var/run/minerva", hostPath)
	}
}

func TestKubeClustersMountTheSecretAsADirectory(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["kubeClusters.secretName"] = "workload-kubeconfigs"

	// Act
	dep := find(t, render(t, sets), "Deployment")
	env := envMap(dep)

	// Assert
	if got, want := env["PLATFORM_KUBE_CLUSTERS_DIR"], "/etc/minerva/kubeconfigs"; got != want {
		t.Errorf("PLATFORM_KUBE_CLUSTERS_DIR = %q, want %q", got, want)
	}
	var secretName string
	for _, v := range dep.Spec.Template.Spec.Volumes {
		if v.Name == "kubeconfigs" && v.Secret != nil {
			secretName = v.Secret.SecretName
		}
	}
	if secretName != "workload-kubeconfigs" {
		t.Errorf("kubeconfigs volume secret = %q, want workload-kubeconfigs", secretName)
	}
}

func TestSingleClusterSetupSetsNoKubeClusters(t *testing.T) {
	// Arrange / Act
	env := envMap(find(t, render(t, baseSets()), "Deployment"))

	// Assert
	if _, ok := env["PLATFORM_KUBE_CLUSTERS_DIR"]; ok {
		t.Error("PLATFORM_KUBE_CLUSTERS_DIR must be absent so the in-cluster config serves the default cluster")
	}
}

func TestKubeClustersRequireTheSecretName(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["kubeClusters.tokenClusterIDs[0]"] = "c1"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatalf("rendered kubeClusters.tokenClusterIDs without a Secret to mount them from\n%s", out)
	}
	if !strings.Contains(out, "kubeClusters.secretName") {
		t.Errorf("error does not name the missing value: %s", out)
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["config.images[0]"] = "debian:stable"
	sets["config.images[1]"] = "python:3"
	sets["config.registryHost"] = "registry.example.com"
	sets["config.maxWorkspaces"] = "20"
	sets["config.shutdownTimeout"] = "45s"
	sets["audit.writerAddr"] = "audit-writer.paas-system:9090"
	sets["audit.sourceService"] = "workspace"
	optional := []string{
		"WORKSPACE_ADMIN_IMAGES", "WORKSPACE_ADMIN_REGISTRY_HOST", "WORKSPACE_ADMIN_MAX_WORKSPACES",
		"WORKSPACE_ADMIN_SHUTDOWN_TIMEOUT",
		"WORKSPACE_ADMIN_AUDIT_WRITER_ADDR", "WORKSPACE_ADMIN_AUDIT_SOURCE_SERVICE",
	}

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	for _, name := range optional {
		if _, ok := off[name]; ok {
			t.Errorf("%s must be absent by default", name)
		}
	}
	for name, want := range map[string]string{
		"WORKSPACE_ADMIN_IMAGES":               "debian:stable,python:3",
		"WORKSPACE_ADMIN_REGISTRY_HOST":        "registry.example.com",
		"WORKSPACE_ADMIN_MAX_WORKSPACES":       "20",
		"WORKSPACE_ADMIN_SHUTDOWN_TIMEOUT":     "45s",
		"WORKSPACE_ADMIN_AUDIT_WRITER_ADDR":    "audit-writer.paas-system:9090",
		"WORKSPACE_ADMIN_AUDIT_SOURCE_SERVICE": "workspace",
	} {
		if on[name] != want {
			t.Errorf("%s = %q, want %q", name, on[name], want)
		}
	}
}

func TestNetworkPolicyAdmitsOnlyTheTraefikNamespaceOnBothListeners(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "workspace-admin" {
		t.Errorf("podSelector = %v, want app=workspace-admin", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress (egress reaches IAM, Project, Hydra and every workload cluster)", np.Spec.PolicyTypes)
	}
	if len(np.Spec.Ingress) != 1 || len(np.Spec.Ingress[0].From) != 1 {
		t.Fatalf("ingress = %+v, want one rule with one source", np.Spec.Ingress)
	}
	if got := np.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]; got != "traefik" {
		t.Errorf("source namespace = %q, want traefik", got)
	}
	var ports []string
	for _, p := range np.Spec.Ingress[0].Ports {
		ports = append(ports, p.Port)
	}
	if strings.Join(ports, ",") != "http,svc-operator" {
		t.Errorf("ports = %v, want http and svc-operator", ports)
	}
}

func TestNetworkPolicyAdmitsPrometheusOnTheTenantPortOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert: /metrics is on the tenant listener; the internal one stays off Prometheus.
	got := map[string]string{}
	for _, rule := range np.Spec.Ingress {
		var ports []string
		for _, p := range rule.Ports {
			ports = append(ports, p.Port)
		}
		got[rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]] = strings.Join(ports, ",")
	}
	want := map[string]string{"traefik": "http,svc-operator", "monitoring": "http"}
	for ns, ports := range want {
		if got[ns] != ports {
			t.Errorf("namespace %s admitted on %q, want %q", ns, got[ns], ports)
		}
	}
	if len(got) != len(want) {
		t.Errorf("admitted namespaces = %v, want exactly %v", got, want)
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

// The internal listeners re-verify the caller's token (ADR-0141, IMP-69), so
// the process needs the verifier settings; the audience is the gateway's.
func TestStatusListenerVerifierSettingsReachTheProcess(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	flat := strings.Join(strings.Fields(out), " ")
	for name, v := range map[string]string{
		"WORKSPACE_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"WORKSPACE_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"WORKSPACE_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}

func TestEachWorkloadClusterGetsATokenOfItsOwnAudience(t *testing.T) {
	tokenassert.PerCluster(t, baseSets(), helmTemplate)
}
