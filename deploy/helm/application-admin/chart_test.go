// Package applicationadminchart holds the Helm chart that deploys
// application-admin into the Platform cluster (ADR-0097: admin-tier processes
// run once, in the Platform cluster, and reach every workload cluster through
// PLATFORM_KUBE_CLUSTERS_DIR) and a test that guards its required wiring.
package applicationadminchart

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
	"image.repository":               "registry.example/minerva/application-admin",
	"image.tag":                      "v0.0.1",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
	"config.iamPlatformAdminAddr":    "iam-admin.paas-system:9096",
	"config.projectAddr":             "https://platform.example.com",
	"config.appsBaseDomain":          "apps.example.com",
	"hydra.tokenURL":                 "https://platform.example.com/oauth2/token",
	"hydra.clientID":                 "application-admin",
	"hydra.clientSecretRef.name":     "application-admin-hydra",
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
	args := []string{"template", "application-admin", ".", "--namespace", "paas-system"}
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
				t.Fatalf("rendered without %s; application-admin would refuse to start", key)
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
	if spec.ServiceAccountName != "application-admin" {
		t.Errorf("serviceAccountName = %q, want application-admin", spec.ServiceAccountName)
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
	if c.Image != "registry.example/minerva/application-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesBothListenersByTheBareHostAndTheProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment"))

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	if got["http"] != 80 || got["svc-operator"] != 8096 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=80 svc-operator=8096", got)
	}
	if env["APPLICATION_ADMIN_HTTP_ADDR"] != ":8095" || env["APPLICATION_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8096" {
		t.Errorf("listener addrs = %q / %q must match the process ports the Service targets",
			env["APPLICATION_ADMIN_HTTP_ADDR"], env["APPLICATION_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRequiredConfigAndHydraSecretReachTheProcess(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")
	env := envMap(dep)
	var secretRef string
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "APPLICATION_ADMIN_HYDRA_CLIENT_SECRET" && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			secretRef = e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}

	// Assert
	for name, want := range map[string]string{
		"APPLICATION_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "iam-admin.paas-system:9096",
		"APPLICATION_ADMIN_PROJECT_ADDR":            "https://platform.example.com",
		"PLATFORM_APPS_BASE_DOMAIN":                 "apps.example.com",
		"APPLICATION_ADMIN_HYDRA_TOKEN_URL":         "https://platform.example.com/oauth2/token",
		"APPLICATION_ADMIN_HYDRA_CLIENT_ID":         "application-admin",
		"IAM_NODEAGENT_SOCKET_PATH":                 "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if secretRef != "application-admin-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", secretRef)
	}
}

func TestMountsTheNodeAgentSocketDirectoryReadOnly(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec

	// Assert
	var hostPath string
	for _, v := range spec.Volumes {
		if v.HostPath != nil {
			hostPath = v.HostPath.Path
		}
	}
	if hostPath != "/var/run/minerva" {
		t.Errorf("hostPath = %q, want the iam-nodeagent socketDir", hostPath)
	}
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

func TestKubeClustersMountTheSecretAsADirectory(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["kubeClusters.secretName"] = "workload-kubeconfigs"

	// Act
	dep := find(t, render(t, sets), "Deployment")

	// Assert
	got := envMap(dep)["PLATFORM_KUBE_CLUSTERS_DIR"]
	want := "/etc/minerva/kubeconfigs"
	if got != want {
		t.Errorf("PLATFORM_KUBE_CLUSTERS_DIR = %q, want %q", got, want)
	}
	var secret string
	for _, v := range dep.Spec.Template.Spec.Volumes {
		if v.Secret != nil {
			secret = v.Secret.SecretName
		}
	}
	if secret != "workload-kubeconfigs" {
		t.Errorf("kubeconfig Secret volume = %q", secret)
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
		t.Fatalf("rendered clusters without a kubeconfig Secret\n%s", out)
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["config.projectPlatformAdminAddr"] = "project-admin.paas-system:9097"
	sets["config.orphanReportInterval"] = "2h"
	sets["config.webhookSecretNamespace"] = "paas-system"
	sets["audit.writerAddr"] = "audit-writer.paas-system:9090"
	sets["config.volumeRWXStorageClass"] = "longhorn-rwx"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	for name, want := range map[string]string{
		"APPLICATION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR": "project-admin.paas-system:9097",
		"APPLICATION_ADMIN_ORPHAN_REPORT_INTERVAL":      "2h",
		"APPLICATION_ADMIN_WEBHOOK_SECRET_NAMESPACE":    "paas-system",
		"APPLICATION_ADMIN_AUDIT_WRITER_ADDR":           "audit-writer.paas-system:9090",
		"PLATFORM_VOLUME_RWX_STORAGE_CLASS":             "longhorn-rwx",
	} {
		if _, ok := off[name]; ok {
			t.Errorf("%s must be absent by default", name)
		}
		if on[name] != want {
			t.Errorf("%s = %q, want %q", name, on[name], want)
		}
	}
}

func TestAuditRequiresNothingBeyondTheSharedHydraClient(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.paas-system:9090"
	sets["audit.sourceService"] = "application"

	// Act
	env := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if env["APPLICATION_ADMIN_AUDIT_SOURCE_SERVICE"] != "application" {
		t.Errorf("source service = %q", env["APPLICATION_ADMIN_AUDIT_SOURCE_SERVICE"])
	}
}

func githubAppSets() map[string]string {
	sets := baseSets()
	sets["githubApp.appID"] = "42"
	sets["githubApp.slug"] = "minerva-dev"
	sets["githubApp.clientID"] = "Iv1.abc"
	sets["githubApp.secretName"] = "github-app"
	return sets
}

func TestGitHubAppIsOffByDefault(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")

	// Assert
	for name := range envMap(dep) {
		if strings.HasPrefix(name, "APPLICATION_ADMIN_GITHUB_APP_") {
			t.Errorf("%s must not be set while githubApp.appID is empty", name)
		}
	}
}

func TestGitHubAppSettingsReachTheProcessWithSecretsOnlyThroughReferences(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, githubAppSets()), "Deployment")
	env := envMap(dep)

	// Assert
	for name, want := range map[string]string{
		"APPLICATION_ADMIN_GITHUB_APP_ID":                "42",
		"APPLICATION_ADMIN_GITHUB_APP_SLUG":              "minerva-dev",
		"APPLICATION_ADMIN_GITHUB_APP_CLIENT_ID":         "Iv1.abc",
		"APPLICATION_ADMIN_GITHUB_APP_NAMESPACE":         "paas-system",
		"APPLICATION_ADMIN_GITHUB_APP_CLIENT_SECRET_REF": "env:APPLICATION_ADMIN_GITHUB_APP_CLIENT_SECRET_VALUE",
		"APPLICATION_ADMIN_GITHUB_APP_PRIVATE_KEY_REF":   "file:/etc/minerva/github-app/private-key.pem",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	var fromSecret string
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "APPLICATION_ADMIN_GITHUB_APP_CLIENT_SECRET_VALUE" {
			if e.Value != "" || e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
				t.Fatalf("the client secret must come from a secretKeyRef, got %+v", e)
			}
			fromSecret = e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	if fromSecret != "github-app/client-secret" {
		t.Errorf("client secret ref = %q", fromSecret)
	}
	var mounted bool
	for _, m := range dep.Spec.Template.Spec.Containers[0].VolumeMounts {
		if m.Name == "github-app" && m.MountPath == "/etc/minerva/github-app" && m.ReadOnly {
			mounted = true
		}
	}
	if !mounted {
		t.Error("the private key Secret must be mounted read-only at /etc/minerva/github-app")
	}
}

func TestGitHubAppRequiresItsSettingsOnceEnabled(t *testing.T) {
	for _, missing := range []string{"githubApp.slug", "githubApp.clientID", "githubApp.secretName"} {
		sets := githubAppSets()
		delete(sets, missing)

		if out, err := helmTemplate(sets); err == nil {
			t.Errorf("rendering without %s must fail, got:\n%s", missing, out)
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
	if np.Spec.PodSelector.MatchLabels["app"] != "application-admin" {
		t.Errorf("podSelector = %v, want app=application-admin", np.Spec.PodSelector.MatchLabels)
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
		t.Errorf("ports = %v, want http and svc-operator (the :8096 operator guard trusts headers only Traefik sets, ADR-0082)", ports)
	}
}

func TestNetworkPolicyAdmitsPrometheusOnTheTenantPortOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert: /metrics is on the tenant listener; the operator port (ADR-0082) stays Traefik-only.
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
		"APPLICATION_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"APPLICATION_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"APPLICATION_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}

func TestEachWorkloadClusterGetsATokenOfItsOwnAudience(t *testing.T) {
	tokenassert.PerCluster(t, baseSets(), helmTemplate)
}

func TestKubeClusterTokensAreMountedForTheDeclaredClusterIDs(t *testing.T) {
	// Arrange: IDs are declared in values, not read from the Secret, so a
	// cluster added later with a declared ID needs no new Pod definition.
	sets := baseSets()
	sets["kubeClusters.secretName"] = "workload-kubeconfigs"
	sets["kubeClusters.tokenAudiencePrefix"] = "minerva-workload"
	sets["kubeClusters.tokenClusterIDs[0]"] = "w2"
	sets["kubeClusters.tokenClusterIDs[1]"] = "w1"
	sets["kubeClusters.tokenClusterIDs[2]"] = "default"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	w1, w2 := strings.Index(out, "audience: \"minerva-workload-w1\""), strings.Index(out, "audience: \"minerva-workload-w2\"")
	if w1 < 0 || w2 < w1 {
		t.Errorf("token audiences w1 at %d, w2 at %d; want both, sorted", w1, w2)
	}
	if strings.Contains(out, "minerva-workload-default") {
		t.Error("a token was mounted for the default cluster, which is reached in-cluster")
	}
}
