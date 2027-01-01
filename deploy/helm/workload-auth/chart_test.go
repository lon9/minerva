// Package workloadauthchart holds the Helm chart that deploys workload-auth,
// the ForwardAuth service behind every workload cluster's Traefik for
// IAM-authenticated Applications and Functions (ADR-0111, ADR-0122), and a test
// that guards its required wiring.
package workloadauthchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helm/internal/caassert"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/workload-auth",
	"image.tag":                      "v0.0.1",
	"config.jwksURL":                 "https://platform.example.com/.well-known/jwks.json",
	"config.jwtIssuer":               "https://platform.example.com",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Ports []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template struct {
			Spec struct {
				ServiceAccountName           string `yaml:"serviceAccountName"`
				AutomountServiceAccountToken *bool  `yaml:"automountServiceAccountToken"`
				SecurityContext              struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
				Containers []struct {
					Env []struct {
						Name  string `yaml:"name"`
						Value string `yaml:"value"`
					} `yaml:"env"`
					VolumeMounts []struct {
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
	args := []string{"template", "workload-auth", ".", "--namespace", "paas-system"}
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

func named(t *testing.T, objs []k8sObject, kind, name string) k8sObject {
	t.Helper()
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			return o
		}
	}
	t.Fatalf("no %s/%s rendered", kind, name)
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
				t.Fatalf("rendered without %s; the process would refuse to start", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRunsNonRootWithReadOnlyRootFilesystemAndNoServiceAccountToken(t *testing.T) {
	// Arrange / Act
	spec := named(t, render(t, baseSets()), "Deployment", "workload-auth").Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if spec.ServiceAccountName != "workload-auth" {
		t.Errorf("serviceAccountName = %q, want workload-auth", spec.ServiceAccountName)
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
	if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
		t.Error("workload-auth needs no Kubernetes access and must not mount a token")
	}
}

func TestServiceExposesTheListenerAtTheProcessPort(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := named(t, objs, "Service", "workload-auth")
	env := envMap(named(t, objs, "Deployment", "workload-auth"))

	// Assert
	if len(svc.Spec.Ports) != 1 || svc.Spec.Ports[0].Port != 8117 || env["WORKLOAD_AUTH_HTTP_ADDR"] != ":8117" {
		t.Errorf("port = %+v / %q, want 8117", svc.Spec.Ports, env["WORKLOAD_AUTH_HTTP_ADDR"])
	}
}

func TestRequiredConfigReachesTheProcess(t *testing.T) {
	// Arrange / Act
	env := envMap(named(t, render(t, baseSets()), "Deployment", "workload-auth"))

	// Assert
	for name, want := range map[string]string{
		"WORKLOAD_AUTH_JWKS_URL":    "https://platform.example.com/.well-known/jwks.json",
		"WORKLOAD_AUTH_JWT_ISSUER":  "https://platform.example.com",
		"IAM_NODEAGENT_SOCKET_PATH": "/var/run/minerva/authz.sock",
	} {
		if got := env[name]; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	// Arrange
	off := envMap(named(t, render(t, baseSets()), "Deployment", "workload-auth"))
	sets := baseSets()
	sets["config.jwtAudience"] = "minerva-gateway"
	sets["authz.fallbackAddr"] = "iam-authz.paas-system:8081"
	sets["otlpEndpoint"] = "http://otel-collector:4317"

	// Act
	on := envMap(named(t, render(t, sets), "Deployment", "workload-auth"))

	// Assert
	for _, name := range []string{"WORKLOAD_AUTH_JWT_AUDIENCE", "WORKLOAD_AUTH_AUTHZ_FALLBACK_ADDR", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		if _, ok := off[name]; ok {
			t.Errorf("%s must be absent by default so the process default applies", name)
		}
		if on[name] == "" {
			t.Errorf("%s did not reach the process when set", name)
		}
	}
}

func TestMountsTheNodeAgentSocketDirectoryReadOnly(t *testing.T) {
	// Arrange / Act
	var ro bool
	for _, m := range named(t, render(t, baseSets()), "Deployment", "workload-auth").Spec.Template.Spec.Containers[0].VolumeMounts {
		if m.MountPath == "/var/run/minerva" {
			ro = m.ReadOnly
		}
	}

	// Assert
	if !ro {
		t.Error("the socket directory must be mounted read-only; only the Node Agent creates it")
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

func TestTheCABundleIsMountedOnlyWhenItsConfigMapIsNamed(t *testing.T) {
	// Arrange
	named := baseSets()
	named["platformCA.configMapName"] = "installation-ca"

	// Act
	without, withoutErr := helmTemplate(baseSets())
	with, withErr := helmTemplate(named)

	// Assert
	if withoutErr != nil || withErr != nil {
		t.Fatalf("helm template: %v / %v", withoutErr, withErr)
	}
	caassert.Absent(t, without, "WORKLOAD_AUTH_PLATFORM_CA_FILE")
	caassert.Mounted(t, with, "WORKLOAD_AUTH_PLATFORM_CA_FILE", "installation-ca")
}
