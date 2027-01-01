// Package organizationadminchart holds the Helm chart that deploys
// organization-admin (Organization Service, ADR-0058) into the Platform cluster
// and a test that guards its required wiring: the tenant and platform listeners,
// the database URL, the JWT verifier the platform listener needs, the optional
// Hydra client for audit and notification senders, and the network policy that
// keeps the platform listener off the public entryPoint.
package organizationadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/organization-admin",
	"image.tag":                      "v0.0.1",
	"database.urlSecretRef.name":     "organization-database",
	"database.urlSecretRef.key":      "url",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
}

// federatedSenderSets turns on audit recording, which makes the Hydra client
// mandatory: the process refuses to start with a writer address and no client.
var federatedSenderSets = map[string]string{
	"audit.writerAddr":           "audit-writer.paas-system:9096",
	"hydra.tokenURL":             "https://platform.example.com/oauth2/token",
	"hydra.clientID":             "organization-admin",
	"hydra.clientSecretRef.name": "organization-admin-hydra",
	"hydra.clientSecretRef.key":  "client-secret",
}

type container struct {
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
	Ports []struct {
		Name          string `yaml:"name"`
		ContainerPort int    `yaml:"containerPort"`
	} `yaml:"ports"`
	SecurityContext struct {
		AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
		ReadOnlyRootFilesystem   *bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
}

type podSpec struct {
	ServiceAccountName            string `yaml:"serviceAccountName"`
	TerminationGracePeriodSeconds int    `yaml:"terminationGracePeriodSeconds"`
	SecurityContext               struct {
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
	args := []string{"template", "organization-admin", ".", "--namespace", "paas-system"}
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

func copySets(base map[string]string, extra ...map[string]string) map[string]string {
	out := make(map[string]string, len(base))
	for k, v := range base {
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
			sets := copySets(requiredSets)
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s; organization-admin would refuse to start", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestHydraClientIsRequiredOnlyWhenAFederatedSenderIsOn(t *testing.T) {
	t.Run("no sender, no client", func(t *testing.T) {
		if _, err := helmTemplate(copySets(requiredSets)); err != nil {
			t.Fatalf("a deployment without audit or notification must not need Hydra: %v", err)
		}
	})
	t.Run("audit writer without client fails", func(t *testing.T) {
		sets := copySets(requiredSets, map[string]string{"audit.writerAddr": "audit-writer.paas-system:9096"})
		out, err := helmTemplate(sets)
		if err == nil || !strings.Contains(out, "required") {
			t.Fatalf("audit on without hydra must fail with a required error, got err=%v out=%s", err, out)
		}
	})
	t.Run("notification worker without client fails", func(t *testing.T) {
		sets := copySets(requiredSets, map[string]string{"notification.workerAddr": "notification-worker.paas-system:9097"})
		out, err := helmTemplate(sets)
		if err == nil || !strings.Contains(out, "required") {
			t.Fatalf("notification on without hydra must fail with a required error, got err=%v out=%s", err, out)
		}
	})
}

func TestRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, requiredSets), "Deployment").Spec.Template.Spec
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
	if c.Image != "registry.example/minerva/organization-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesBothListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, requiredSets)
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	if got["http"] != 80 || got["platform"] != 8094 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=80 platform=8094", got)
	}
	if env["ORGANIZATION_ADMIN_HTTP_ADDR"] != ":8093" || env["ORGANIZATION_ADMIN_PLATFORM_HTTP_ADDR"] != ":8094" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["ORGANIZATION_ADMIN_HTTP_ADDR"], env["ORGANIZATION_ADMIN_PLATFORM_HTTP_ADDR"])
	}
}

func TestRequiredConfigAndSecretsReachTheProcess(t *testing.T) {
	// Arrange / Act
	c := find(t, render(t, requiredSets), "Deployment").Spec.Template.Spec.Containers[0]
	env := envMap(c)

	// Assert
	for name, want := range map[string]string{
		"ORGANIZATION_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"ORGANIZATION_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"ORGANIZATION_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "ORGANIZATION_ADMIN_DATABASE_URL"); got != "organization-database/url" {
		t.Errorf("database URL must come from a secretKeyRef, got %q", got)
	}
}

func TestHydraSettingsReachTheProcessOnlyWithAFederatedSender(t *testing.T) {
	// Arrange
	sets := copySets(requiredSets, federatedSenderSets)

	// Act
	c := find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0]
	env := envMap(c)

	// Assert
	if env["ORGANIZATION_ADMIN_HYDRA_TOKEN_URL"] != "https://platform.example.com/oauth2/token" ||
		env["ORGANIZATION_ADMIN_HYDRA_CLIENT_ID"] != "organization-admin" {
		t.Errorf("hydra settings not rendered: %v", env)
	}
	if got := secretRef(c, "ORGANIZATION_ADMIN_HYDRA_CLIENT_SECRET"); got != "organization-admin-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", got)
	}

	// And absent when no sender is on.
	idle := envMap(find(t, render(t, requiredSets), "Deployment").Spec.Template.Spec.Containers[0])
	for _, name := range []string{"ORGANIZATION_ADMIN_HYDRA_TOKEN_URL", "ORGANIZATION_ADMIN_HYDRA_CLIENT_ID", "ORGANIZATION_ADMIN_AUDIT_WRITER_ADDR"} {
		if _, ok := idle[name]; ok {
			t.Errorf("%s is set with no federated sender", name)
		}
	}
}

func TestDoesNotMountTheNodeAgentSocket(t *testing.T) {
	// Organization Service never calls pkg/authz (ADR-0058), so it has no
	// reason to reach the node agent's socket directory.
	for _, v := range find(t, render(t, requiredSets), "Deployment").Spec.Template.Spec.Volumes {
		if v["name"] == "authz-socket-dir" {
			t.Error("organization-admin must not mount the node agent socket directory")
		}
	}
}

func TestPodGracePeriodOutlastsTheShutdownSequence(t *testing.T) {
	spec := find(t, render(t, requiredSets), "Deployment").Spec.Template.Spec
	if spec.TerminationGracePeriodSeconds <= 45 {
		t.Errorf("terminationGracePeriodSeconds = %d, must exceed the 45s shutdown sequence", spec.TerminationGracePeriodSeconds)
	}
}

func TestPodsCarryTheAuditSenderLabel(t *testing.T) {
	labels := find(t, render(t, requiredSets), "Deployment").Spec.Template.Metadata.Labels
	if labels["app.kubernetes.io/name"] != "organization-admin" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=organization-admin", labels)
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"ORGANIZATION_ADMIN_INTERNAL_PROJECT_ID", "ORGANIZATION_ADMIN_DATABASE_MAX_CONNS",
		"ORGANIZATION_ADMIN_SHUTDOWN_TIMEOUT", "ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE",
		"ORGANIZATION_ADMIN_NOTIFICATION_WORKER_ADDR", "ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	t.Run("unset", func(t *testing.T) {
		env := envMap(find(t, render(t, requiredSets), "Deployment").Spec.Template.Spec.Containers[0])
		for _, name := range optional {
			if _, ok := env[name]; ok {
				t.Errorf("%s is set by default; the process default must apply", name)
			}
		}
	})
	t.Run("set", func(t *testing.T) {
		sets := copySets(requiredSets, federatedSenderSets, map[string]string{
			"config.internalProjectID":   "00000000-0000-0000-0000-000000000001",
			"config.databaseMaxConns":    "8",
			"config.shutdownTimeout":     "20s",
			"audit.sourceService":        "organization",
			"notification.workerAddr":    "notification-worker.paas-system:9097",
			"notification.sourceService": "organization",
			"otlpEndpoint":               "http://otel-collector:4318",
		})
		env := envMap(find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0])
		for name, want := range map[string]string{
			"ORGANIZATION_ADMIN_INTERNAL_PROJECT_ID":         "00000000-0000-0000-0000-000000000001",
			"ORGANIZATION_ADMIN_DATABASE_MAX_CONNS":          "8",
			"ORGANIZATION_ADMIN_SHUTDOWN_TIMEOUT":            "20s",
			"ORGANIZATION_ADMIN_AUDIT_WRITER_ADDR":           "audit-writer.paas-system:9096",
			"ORGANIZATION_ADMIN_AUDIT_SOURCE_SERVICE":        "organization",
			"ORGANIZATION_ADMIN_NOTIFICATION_WORKER_ADDR":    "notification-worker.paas-system:9097",
			"ORGANIZATION_ADMIN_NOTIFICATION_SOURCE_SERVICE": "organization",
			"OTEL_EXPORTER_OTLP_ENDPOINT":                    "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}

func TestNetworkPolicyAdmitsTraefikOnTenantPortAndCallersOnlyOnThePlatformPort(t *testing.T) {
	// Arrange
	sets := copySets(requiredSets, map[string]string{
		"networkPolicy.traefikNamespace":            "traefik",
		"networkPolicy.platformCallerNamespaces[0]": "project",
	})

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "organization-admin" {
		t.Errorf("podSelector = %v, want app=organization-admin", np.Spec.PodSelector.MatchLabels)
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
	// The platform listener trusts only its named callers; Traefik must not
	// reach it, or the public entryPoint would expose OrganizationPlatformAdminService.
	want := map[string]string{"traefik": "http", "project": "platform"}
	for ns, ports := range want {
		if got[ns] != ports {
			t.Errorf("namespace %s admitted on %q, want %q", ns, got[ns], ports)
		}
	}
	if len(got) != len(want) {
		t.Errorf("admitted namespaces = %v, want exactly %v", got, want)
	}
}

func TestNetworkPolicyAdmitsPrometheusOnTheTenantPortOnly(t *testing.T) {
	// Arrange
	sets := copySets(requiredSets, map[string]string{
		"networkPolicy.traefikNamespace":    "traefik",
		"networkPolicy.prometheusNamespace": "monitoring",
	})

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert: /metrics is on the tenant listener; the platform port stays closed to Prometheus.
	got := map[string]string{}
	for _, rule := range np.Spec.Ingress {
		var ports []string
		for _, p := range rule.Ports {
			ports = append(ports, p.Port)
		}
		got[rule.From[0].NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"]] = strings.Join(ports, ",")
	}
	want := map[string]string{"traefik": "http", "monitoring": "http"}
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

func TestIAMPlatformAddrNeedsTheHydraClientAndReachesTheProcess(t *testing.T) {
	// Excluding a member removes their Project access through IAM as the trusted
	// ServiceAccount (ADR-0139), so the address needs the Hydra client.
	t.Run("without the client fails", func(t *testing.T) {
		sets := copySets(requiredSets, map[string]string{"iam.platformAddr": "traefik-internal.traefik:8001"})
		out, err := helmTemplate(sets)
		if err == nil || !strings.Contains(out, "required") {
			t.Fatalf("iam.platformAddr without hydra must fail with a required error, got err=%v out=%s", err, out)
		}
	})
	t.Run("with the client reaches the process", func(t *testing.T) {
		sets := copySets(requiredSets, map[string]string{
			"iam.platformAddr":           "traefik-internal.traefik:8001",
			"hydra.tokenURL":             "https://platform.example.com/oauth2/token",
			"hydra.clientID":             "organization-admin",
			"hydra.clientSecretRef.name": "organization-admin-hydra",
			"hydra.clientSecretRef.key":  "client-secret",
		})
		c := find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0]
		env := envMap(c)
		if env["ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR"] != "traefik-internal.traefik:8001" || env["ORGANIZATION_ADMIN_HYDRA_CLIENT_ID"] != "organization-admin" {
			t.Errorf("iam address or hydra client not rendered: %v", env)
		}
	})
	t.Run("absent when unset", func(t *testing.T) {
		env := envMap(find(t, render(t, requiredSets), "Deployment").Spec.Template.Spec.Containers[0])
		if _, ok := env["ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR"]; ok {
			t.Error("ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR is set although iam.platformAddr is empty")
		}
	})
}
