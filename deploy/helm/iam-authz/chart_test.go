// Package iamauthzchart holds the Helm chart that deploys iam-authz (IAM Authz,
// ADR-0005) into the iam namespace and a test that guards its required wiring:
// the ForwardAuth HTTP listener Traefik dials, the gRPC listener the authz
// client's fallback dials, the database and Valkey settings, and the JWT
// verification inputs.
package iamauthzchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// releaseNamespace is the namespace deploy/helm/traefik/dynamic and deploy/helm/prometheus
// already address iam-authz in (iam-authz.iam.svc.cluster.local).
const releaseNamespace = "iam"

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/iam-authz",
	"image.tag":                      "v0.0.1",
	"database.urlSecretRef.name":     "iam-authz-database",
	"database.urlSecretRef.key":      "url",
	"valkey.addr":                    "valkey.iam.svc.cluster.local:6379",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
}

type container struct {
	Image string `yaml:"image"`
	Ports []struct {
		Name          string `yaml:"name"`
		ContainerPort int    `yaml:"containerPort"`
	} `yaml:"ports"`
	Env []struct {
		Name      string `yaml:"name"`
		Value     string `yaml:"value"`
		ValueFrom *struct {
			SecretKeyRef *struct {
				Name string `yaml:"name"`
				Key  string `yaml:"key"`
			} `yaml:"secretKeyRef"`
		} `yaml:"valueFrom"`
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
			Name       string `yaml:"name"`
			Port       int    `yaml:"port"`
			TargetPort string `yaml:"targetPort"`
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
	args := []string{"template", "iam-authz", ".", "--namespace", releaseNamespace}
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
				t.Fatalf("rendered without %s; iam-authz would refuse to start", key)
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
	if c.Image != "registry.example/minerva/iam-authz:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
	if spec.ServiceAccountName != "iam-authz" {
		t.Errorf("serviceAccountName = %q, want iam-authz", spec.ServiceAccountName)
	}
}

func TestServiceFrontsForwardAuthOnPort80AndGRPCOnItsOwnPort(t *testing.T) {
	// Arrange
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment").Spec.Template.Spec.Containers[0])

	// Act
	got := map[string]int{}
	target := map[string]string{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
		target[p.Name] = p.TargetPort
	}

	// Assert
	// deploy/helm/traefik/dynamic/middlewares.yml dials http://iam-authz.iam.svc.cluster.local/forwardauth
	// (port 80), and pkg/authz's fallback dials iam-authz on the gRPC port 9095.
	if svc.Metadata.Name != "iam-authz" || svc.Metadata.Namespace != releaseNamespace {
		t.Errorf("service = %s/%s, want iam/iam-authz", svc.Metadata.Namespace, svc.Metadata.Name)
	}
	if got["http"] != 80 || got["grpc"] != 9095 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=80 grpc=9095", got)
	}
	if target["http"] != "http" || target["grpc"] != "grpc" {
		t.Errorf("targetPorts = %+v, want the named container ports", target)
	}
	if env["IAM_AUTHZ_HTTP_ADDR"] != ":8080" || env["IAM_AUTHZ_GRPC_ADDR"] != ":9095" {
		t.Errorf("listener addrs = %q / %q", env["IAM_AUTHZ_HTTP_ADDR"], env["IAM_AUTHZ_GRPC_ADDR"])
	}
}

func TestRunsTwoReplicasBecauseEveryAuthorizationCheckGoesThroughIt(t *testing.T) {
	if got := find(t, render(t, baseSets()), "Deployment").Spec.Replicas; got != 2 {
		t.Errorf("replicas = %d, want 2", got)
	}
}

func TestRequiredConfigAndSecretsReachTheProcess(t *testing.T) {
	// Arrange / Act
	c := deploymentContainer(t, baseSets())
	env := envMap(c)

	// Assert
	for name, want := range map[string]string{
		"IAM_AUTHZ_VALKEY_ADDR":  "valkey.iam.svc.cluster.local:6379",
		"IAM_AUTHZ_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"IAM_AUTHZ_JWT_ISSUER":   "https://platform.example.com/",
		"IAM_AUTHZ_JWT_AUDIENCE": "minerva-gateway",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "IAM_AUTHZ_DATABASE_URL"); got != "iam-authz-database/url" {
		t.Errorf("database URL must come from a secretKeyRef, got %q", got)
	}
}

func TestNeedsNoNodeAgentSocketOrMigrationJob(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	spec := find(t, objs, "Deployment").Spec.Template.Spec

	// Assert: IAM Authz is the authorization server itself, not a pkg/authz
	// client, and its binary has no migrate subcommand.
	if len(spec.Volumes) != 0 {
		t.Errorf("volumes = %v, want none", spec.Volumes)
	}
	if _, ok := envMap(spec.Containers[0])["IAM_NODEAGENT_SOCKET_PATH"]; ok {
		t.Error("IAM_NODEAGENT_SOCKET_PATH must not be set: iam-authz does not dial the node agent")
	}
	if has(objs, "Job") {
		t.Error("iam-authz has no migrate subcommand; a migration Job would run a command the binary does not implement")
	}
}

func TestOptionalSettingsAreAbsentUnlessSetAndReachTheProcessWhenSet(t *testing.T) {
	optional := []string{"IAM_AUTHZ_DATABASE_MAX_CONNS", "IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX", "OTEL_EXPORTER_OTLP_ENDPOINT"}
	t.Run("unset", func(t *testing.T) {
		env := envMap(deploymentContainer(t, baseSets()))
		for _, name := range optional {
			if _, ok := env[name]; ok {
				t.Errorf("%s is set by default; the process default must apply", name)
			}
		}
	})
	t.Run("set", func(t *testing.T) {
		sets := baseSets()
		sets["config.databaseMaxConns"] = "20"
		sets["config.valkeyPipelineMultiplex"] = "2"
		sets["otlpEndpoint"] = "http://otel-collector:4318"
		env := envMap(deploymentContainer(t, sets))
		for name, want := range map[string]string{
			"IAM_AUTHZ_DATABASE_MAX_CONNS":        "20",
			"IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX": "2",
			"OTEL_EXPORTER_OTLP_ENDPOINT":         "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}

func TestNetworkPolicyAdmitsTraefikOnHTTPAndGRPCAndCallersOnGRPCOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"
	sets["networkPolicy.grpcCallerNamespaces"] = "{iam,project,application,metering}"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "iam-authz" {
		t.Errorf("podSelector = %v, want app=iam-authz", np.Spec.PodSelector.MatchLabels)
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
		for _, from := range rule.From {
			got[from.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]] = strings.Join(ports, ",")
		}
	}
	want := map[string]string{
		"traefik":     "http,grpc",
		"monitoring":  "http",
		"iam":         "grpc",
		"project":     "grpc",
		"application": "grpc",
		"metering":    "grpc",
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
	if labels["app.kubernetes.io/name"] != "iam-authz" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=iam-authz", labels)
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
