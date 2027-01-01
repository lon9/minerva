// Package applicationwebhookchart holds the Helm chart that deploys
// application-webhook into the Platform cluster (ADR-0097: admin-tier
// processes run once, in the Platform cluster, and reach every workload
// cluster through PLATFORM_KUBE_CLUSTERS_DIR) and a test that guards its required
// wiring.
package applicationwebhookchart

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
	"image.repository":               "registry.example/minerva/application-webhook",
	"image.tag":                      "v0.0.1",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules []any `yaml:"rules"`
	Spec  struct {
		Replicas *int `yaml:"replicas"`
		Ports    []struct {
			Port       int `yaml:"port"`
			TargetPort any `yaml:"targetPort"`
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
	args := []string{"template", "application-webhook", ".", "--namespace", "paas-system"}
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
				t.Fatalf("rendered without %s; a release must never run an unintended build", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")
	spec := dep.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if spec.ServiceAccountName != "application-webhook" {
		t.Errorf("serviceAccountName = %q, want application-webhook", spec.ServiceAccountName)
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot (it is publicly reachable)")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
	if c.Image != "registry.example/minerva/application-webhook:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesTheHTTPPortTraefikRoutesTo(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment"))

	// Assert
	if svc.Metadata.Name != "application-webhook" {
		t.Errorf("service name = %q, want application-webhook (deploy/helm/traefik/dynamic/webhook-ingress-routers.yml)", svc.Metadata.Name)
	}
	if len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 8108 {
		t.Errorf("ports = %+v, want 8108", svc.Spec.Ports)
	}
	if env["APPLICATION_WEBHOOK_HTTP_ADDR"] != ":8108" {
		t.Errorf("HTTP addr = %q, want :8108 to match the Service", env["APPLICATION_WEBHOOK_HTTP_ADDR"])
	}
}

func TestSingleClusterSetupMountsNoKubeconfigs(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")

	// Assert
	if _, ok := envMap(dep)["PLATFORM_KUBE_CLUSTERS_DIR"]; ok {
		t.Error("PLATFORM_KUBE_CLUSTERS_DIR must be absent so the in-cluster config serves the default cluster")
	}
	if len(dep.Spec.Template.Spec.Volumes) != 0 {
		t.Errorf("volumes = %+v, want none", dep.Spec.Template.Spec.Volumes)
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
	spec := dep.Spec.Template.Spec
	if len(spec.Volumes) != 1 || spec.Volumes[0].Secret == nil || spec.Volumes[0].Secret.SecretName != "workload-kubeconfigs" {
		t.Fatalf("volumes = %+v, want the kubeconfig Secret", spec.Volumes)
	}
	mounts := spec.Containers[0].VolumeMounts
	if len(mounts) != 1 || mounts[0].MountPath != "/etc/minerva/kubeconfigs" || !mounts[0].ReadOnly {
		t.Errorf("mounts = %+v, want one read-only mount at /etc/minerva/kubeconfigs", mounts)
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
		t.Fatalf("rendered clusters without a kubeconfig Secret; the Pod would start with unreadable paths\n%s", out)
	}
}

func TestAuditEnvAppearsOnlyWhenWriterAddrIsSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.paas-system:9090"
	sets["audit.hydraTokenURL"] = "https://platform.example.com/oauth2/token"
	sets["audit.hydraClientID"] = "application-webhook"
	sets["audit.hydraClientSecretRef.name"] = "application-webhook-hydra"
	sets["audit.hydraClientSecretRef.key"] = "client-secret"

	// Act
	dep := find(t, render(t, sets), "Deployment")
	on := envMap(dep)

	// Assert
	if _, ok := off["APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR"]; ok {
		t.Error("audit env must be absent when writerAddr is unset")
	}
	if on["APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR"] != "audit-writer.paas-system:9090" {
		t.Errorf("writer addr = %q", on["APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR"])
	}
	var secretRef string
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "APPLICATION_WEBHOOK_HYDRA_CLIENT_SECRET" && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			secretRef = e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	if secretRef != "application-webhook-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", secretRef)
	}
}

func TestAuditRequiresHydraSettingsWhenWriterAddrIsSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.paas-system:9090"

	// Act
	_, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Error("rendered with a writer address but no Hydra client; application-webhook would refuse to start")
	}
}

func TestGitHubAppWebhookIsOffByDefaultAndWiredThroughASecretReference(t *testing.T) {
	// Arrange / Act
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["githubApp.secretName"] = "github-app"
	dep := find(t, render(t, sets), "Deployment")
	on := envMap(dep)

	// Assert
	for name := range off {
		if strings.HasPrefix(name, "APPLICATION_WEBHOOK_GITHUB_APP_") {
			t.Errorf("%s must not be set while githubApp.secretName is empty", name)
		}
	}
	if on["APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_REF"] != "env:APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_VALUE" {
		t.Errorf("secret ref = %q", on["APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_REF"])
	}
	if on["APPLICATION_WEBHOOK_GITHUB_APP_NAMESPACE"] != "paas-system" {
		t.Errorf("namespace = %q, want the release namespace", on["APPLICATION_WEBHOOK_GITHUB_APP_NAMESPACE"])
	}
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_VALUE" && (e.Value != "" || e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil) {
			t.Errorf("the webhook secret must come from a secretKeyRef, got %+v", e)
		}
	}
}

// Every caller reaches the service through Traefik (ForwardAuth or the public
// router), so the network admits the Traefik namespace on the HTTP port, plus
// Prometheus when its namespace is set, and nothing else (IMP-03).
func TestNetworkPolicyAdmitsOnlyTraefikAndPrometheusOnHTTP(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"kind: NetworkPolicy", "kubernetes.io/metadata.name: \"traefik\"", "kubernetes.io/metadata.name: \"monitoring\"", "port: http"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered output lacks %q", want)
		}
	}
}

func TestNetworkPolicyWithoutPrometheusNamespaceAdmitsTraefikOnly(t *testing.T) {
	out, err := helmTemplate(baseSets())
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if strings.Contains(out, "monitoring") {
		t.Errorf("a Prometheus rule rendered although networkPolicy.prometheusNamespace is unset:\n%s", out)
	}
}

func TestEachWorkloadClusterGetsATokenOfItsOwnAudience(t *testing.T) {
	tokenassert.PerCluster(t, baseSets(), helmTemplate)
}
