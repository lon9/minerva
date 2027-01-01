// Package mcpadapterchart holds the Helm chart that deploys mcp-adapter (MCP
// Adapter, ADR-0034/0036) into the Platform cluster and a test that guards its
// required wiring: the tenant and Operator listeners as separate Service ports,
// the self URLs and JWT verifier settings, the Control Plane and platform admin
// endpoints, and the opt-in network policy.
package mcpadapterchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/mcp-adapter",
	"image.tag":                      "v0.0.1",
	"config.selfURL":                 "https://mcp.example.com/",
	"config.controlPlaneEndpoint":    "gateway.example.com:443",
	"config.jwksURL":                 "https://platform.example.com/.well-known/jwks.json",
	"config.jwtIssuer":               "https://platform.example.com/",
	"config.operatorSelfURL":         "https://mcp-operator.internal.example.com/",
	"config.platformAdminEndpoint":   "traefik-internal.traefik.svc.cluster.local:8001",
}

type container struct {
	Image string `yaml:"image"`
	Env   []struct {
		Name  string `yaml:"name"`
		Value string `yaml:"value"`
	} `yaml:"env"`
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
	Volumes    []map[string]any `yaml:"volumes"`
	Containers []container      `yaml:"containers"`
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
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
				Labels      map[string]string `yaml:"labels"`
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"metadata"`
			Spec podSpec `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "mcp-adapter", ".", "--namespace", "paas-system"}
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

func envMap(c container) map[string]string {
	env := map[string]string{}
	for _, e := range c.Env {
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
				t.Fatalf("rendered without %s; mcp-adapter would refuse to start", key)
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
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
	if c.Image != "registry.example/minerva/mcp-adapter:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesTenantAndOperatorListenersAsSeparatePorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	// The operator port must be its own Service port: Traefik's internal
	// entryPoint routes it, and the public entryPoint must never see it (ADR-0036).
	if got["http"] != 8443 || got["operator"] != 8444 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=8443 operator=8444", got)
	}
	if env["MCP_ADAPTER_LISTEN_ADDR"] != ":8443" || env["MCP_ADAPTER_OPERATOR_LISTEN_ADDR"] != ":8444" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["MCP_ADAPTER_LISTEN_ADDR"], env["MCP_ADAPTER_OPERATOR_LISTEN_ADDR"])
	}
}

func TestRunsTwoReplicasWithoutStickyRouting(t *testing.T) {
	// The Streamable HTTP handler is stateless, so any replica serves any request.
	objs := render(t, baseSets())

	if got := find(t, objs, "Deployment").Spec.Replicas; got != 2 {
		t.Errorf("replicas = %d, want 2", got)
	}
	if !has(objs, "PodDisruptionBudget") {
		t.Error("no PodDisruptionBudget: a node drain could take every replica")
	}
}

func TestRequiredConfigReachesTheProcess(t *testing.T) {
	// Arrange / Act
	env := envMap(find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	for name, want := range map[string]string{
		"MCP_ADAPTER_SELF_URL":                "https://mcp.example.com/",
		"MCP_ADAPTER_CONTROL_PLANE_ENDPOINT":  "gateway.example.com:443",
		"MCP_ADAPTER_JWKS_URL":                "https://platform.example.com/.well-known/jwks.json",
		"MCP_ADAPTER_JWT_ISSUER":              "https://platform.example.com/",
		"MCP_ADAPTER_OPERATOR_SELF_URL":       "https://mcp-operator.internal.example.com/",
		"MCP_ADAPTER_PLATFORM_ADMIN_ENDPOINT": "traefik-internal.traefik.svc.cluster.local:8001",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
}

func TestHasNoDatabaseHydraOrNodeAgentSocket(t *testing.T) {
	// mcp-adapter verifies tokens with the JWKS and only dials the Gateway and the
	// platform admin entryPoint. It has no database, no client credentials and no pkg/authz.
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec
	env := envMap(spec.Containers[0])
	for name := range env {
		if strings.Contains(name, "DATABASE") || strings.Contains(name, "HYDRA") || strings.Contains(name, "NODEAGENT") {
			t.Errorf("%s must not be set on mcp-adapter", name)
		}
	}
	if len(spec.Volumes) != 0 {
		t.Errorf("volumes = %v, want none", spec.Volumes)
	}
	if has(render(t, baseSets()), "Job") {
		t.Error("mcp-adapter has no database and no migrate subcommand; a Job would be dead weight")
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	t.Run("unset", func(t *testing.T) {
		if _, ok := envMap(find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0])["OTEL_EXPORTER_OTLP_ENDPOINT"]; ok {
			t.Error("OTEL_EXPORTER_OTLP_ENDPOINT is set by default; the SDK default must apply")
		}
	})
	t.Run("set", func(t *testing.T) {
		sets := baseSets()
		sets["otlpEndpoint"] = "http://otel-collector:4318"
		env := envMap(find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0])
		if env["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://otel-collector:4318" {
			t.Errorf("OTEL_EXPORTER_OTLP_ENDPOINT = %q", env["OTEL_EXPORTER_OTLP_ENDPOINT"])
		}
	})
}

func TestNetworkPolicyAdmitsTraefikOnBothListeners(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "mcp-adapter" {
		t.Errorf("podSelector = %v, want app=mcp-adapter", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress", np.Spec.PolicyTypes)
	}
	if len(np.Spec.Ingress) != 1 || len(np.Spec.Ingress[0].From) != 1 {
		t.Fatalf("ingress = %+v, want one Traefik rule", np.Spec.Ingress)
	}
	rule := np.Spec.Ingress[0]
	if rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] != "traefik" {
		t.Errorf("admitted namespace = %v, want traefik", rule.From[0].NamespaceSelector.MatchLabels)
	}
	var ports []string
	for _, p := range rule.Ports {
		ports = append(ports, p.Port)
	}
	// Traefik routes both entryPoints; the Operator entryPoint is kept internal
	// by Traefik's routers, which a NetworkPolicy cannot tell apart.
	if strings.Join(ports, ",") != "http,operator" {
		t.Errorf("ports = %q, want http,operator", strings.Join(ports, ","))
	}
}

func TestNetworkPolicyHasNoClientRuleByDefault(t *testing.T) {
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"

	np := find(t, render(t, sets), "NetworkPolicy")

	if len(np.Spec.Ingress) != 1 {
		t.Errorf("ingress = %+v, want only the Traefik rule", np.Spec.Ingress)
	}
}

func TestPodsCarryTheStandardNameLabel(t *testing.T) {
	labels := find(t, render(t, requiredSets), "Deployment").Spec.Template.Metadata.Labels
	if labels["app.kubernetes.io/name"] != "mcp-adapter" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=mcp-adapter", labels)
	}
}

func TestMetricsListenerIsItsOwnPortReachedByPrometheusOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	objs := render(t, sets)
	dep := find(t, objs, "Deployment")
	env := envMap(dep.Spec.Template.Spec.Containers[0])
	np := find(t, objs, "NetworkPolicy")

	// Assert: a port of its own, announced for annotation scraping, and only Prometheus may reach it.
	if env["MCP_ADAPTER_METRICS_ADDR"] != ":8445" {
		t.Errorf("MCP_ADAPTER_METRICS_ADDR = %q, want :8445", env["MCP_ADAPTER_METRICS_ADDR"])
	}
	ann := dep.Spec.Template.Metadata.Annotations
	if ann["paas.dev/scrape"] != "true" || ann["paas.dev/scrape-port"] != "8445" {
		t.Errorf("pod annotations = %v, want paas.dev/scrape=true and paas.dev/scrape-port=8445", ann)
	}
	got := map[string]string{}
	for _, rule := range np.Spec.Ingress {
		var ports []string
		for _, p := range rule.Ports {
			ports = append(ports, p.Port)
		}
		got[rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]] = strings.Join(ports, ",")
	}
	if got["monitoring"] != "metrics" {
		t.Errorf("monitoring admitted on %q, want only metrics", got["monitoring"])
	}
	if strings.Contains(got["traefik"], "metrics") {
		t.Errorf("traefik admitted on %q, want no metrics port", got["traefik"])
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
