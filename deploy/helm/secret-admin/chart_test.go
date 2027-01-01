// Package secretadminchart holds the Helm chart that deploys secret-admin (Secret Service,
// ADR-0153) into the Platform cluster and a test that guards its required wiring: the two
// listeners, the secrets, the master key ring and the absence of any Kubernetes API access.
package secretadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/secret-admin",
	"image.tag":                      "v0.0.1",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
	"database.urlSecretRef.name":     "secret-database",
	"database.urlSecretRef.key":      "url",
	"secretEncryptionKeyRef":         "k1=env:SECRET_ADMIN_MASTER_KEY_K1",
	"secretEnv[0].name":              "SECRET_ADMIN_MASTER_KEY_K1",
	"secretEnv[0].secretRef.name":    "secret-admin-master-key",
	"secretEnv[0].secretRef.key":     "k1",
}

type container struct {
	Image string   `yaml:"image"`
	Args  []string `yaml:"args"`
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
}

type podSpec struct {
	ServiceAccountName           string `yaml:"serviceAccountName"`
	AutomountServiceAccountToken *bool  `yaml:"automountServiceAccountToken"`
	RestartPolicy                string `yaml:"restartPolicy"`
	SecurityContext              struct {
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
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Annotations map[string]string `yaml:"annotations"`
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
		BackoffLimit *int `yaml:"backoffLimit"`
		Template     struct {
			Spec podSpec `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "secret-admin", ".", "--namespace", "paas-system"}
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
	keys := map[string]bool{}
	for key := range requiredSets {
		// The three secretEnv[0] fields are one entry; dropping one leaves it incomplete.
		keys[key] = true
	}
	for key := range keys {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := baseSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s; secret-admin would refuse to start", key)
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
	if c.Image != "registry.example/minerva/secret-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesBothListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	if got["http"] != 8130 || got["svc-operator"] != 8131 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=8130 svc-operator=8131", got)
	}
	if env["SECRET_ADMIN_HTTP_ADDR"] != ":8130" || env["SECRET_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8131" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["SECRET_ADMIN_HTTP_ADDR"], env["SECRET_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRequiredConfigAndSecretsReachTheProcess(t *testing.T) {
	// Arrange / Act
	c := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0]
	env := envMap(c)

	// Assert
	for name, want := range map[string]string{
		"SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF": "k1=env:SECRET_ADMIN_MASTER_KEY_K1",
		"IAM_NODEAGENT_SOCKET_PATH":              "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	for name, want := range map[string]string{
		"SECRET_ADMIN_DATABASE_URL":  "secret-database/url",
		"SECRET_ADMIN_MASTER_KEY_K1": "secret-admin-master-key/k1",
	} {
		if got := secretRef(c, name); got != want {
			t.Errorf("%s must come from a secretKeyRef %s, got %q", name, want, got)
		}
	}
}

func TestKeyMaterialIsNeverAPlainValueAndOnlyTheServingPodGetsIt(t *testing.T) {
	// Arrange
	objs := render(t, baseSets())

	// Act / Assert
	for _, e := range find(t, objs, "Deployment").Spec.Template.Spec.Containers[0].Env {
		if (e.Name == "SECRET_ADMIN_MASTER_KEY_K1" || e.Name == "SECRET_ADMIN_DATABASE_URL") && e.Value != "" {
			t.Errorf("%s has an inline value; it must come from a Secret", e.Name)
		}
	}
	for _, e := range find(t, objs, "Job").Spec.Template.Spec.Containers[0].Env {
		if strings.Contains(e.Name, "KEY") {
			t.Errorf("the migration Job gets %s; it needs only the database URL", e.Name)
		}
	}
}

func TestHasNoKubernetesAPIAccess(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	for _, o := range objs {
		switch o.Kind {
		case "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding":
			t.Errorf("chart renders a %s; secret-admin never calls the Kubernetes API", o.Kind)
		}
	}
	token := find(t, objs, "Deployment").Spec.Template.Spec.AutomountServiceAccountToken
	if token == nil || *token {
		t.Error("the pod must not mount a ServiceAccount token")
	}
}

func TestAuditNeedsItsOwnServiceAccountCredential(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.paas-system:9096"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil || !strings.Contains(out, "hydra.") {
		t.Fatalf("rendered audit recording without a Hydra client: %v\n%s", err, out)
	}
}

func TestMountsTheNodeAgentSocketDirectoryReadOnly(t *testing.T) {
	// Arrange / Act
	spec := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec

	// Assert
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
		"SECRET_ADMIN_AUDIT_WRITER_ADDR", "SECRET_ADMIN_AUDIT_SOURCE_SERVICE", "SECRET_ADMIN_AUTHZ_FALLBACK_ADDR",
		"SECRET_ADMIN_HYDRA_TOKEN_URL", "SECRET_ADMIN_ACCESS_RATE_PER_SECOND", "SECRET_ADMIN_ACCESS_BURST",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	t.Run("unset", func(t *testing.T) {
		env := envMap(find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0])
		for _, name := range optional {
			if _, ok := env[name]; ok {
				t.Errorf("%s is set by default; the process default must apply", name)
			}
		}
	})
	t.Run("set", func(t *testing.T) {
		sets := baseSets()
		sets["audit.writerAddr"] = "audit-writer.paas-system:9096"
		sets["audit.sourceService"] = "secret"
		sets["hydra.tokenURL"] = "https://platform.example.com/oauth2/token"
		sets["hydra.clientID"] = "secret-admin"
		sets["hydra.clientSecretRef.name"] = "secret-admin-hydra"
		sets["hydra.clientSecretRef.key"] = "client-secret"
		sets["authz.fallbackAddr"] = "iam-authz.paas-system:9095"
		sets["config.accessRatePerSecond"] = "50"
		sets["config.accessBurst"] = "200"
		sets["otlpEndpoint"] = "http://otel-collector:4318"
		c := find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0]
		env := envMap(c)
		for name, want := range map[string]string{
			"SECRET_ADMIN_AUDIT_WRITER_ADDR":      "audit-writer.paas-system:9096",
			"SECRET_ADMIN_AUDIT_SOURCE_SERVICE":   "secret",
			"SECRET_ADMIN_HYDRA_TOKEN_URL":        "https://platform.example.com/oauth2/token",
			"SECRET_ADMIN_HYDRA_CLIENT_ID":        "secret-admin",
			"SECRET_ADMIN_AUTHZ_FALLBACK_ADDR":    "iam-authz.paas-system:9095",
			"SECRET_ADMIN_ACCESS_RATE_PER_SECOND": "50",
			"SECRET_ADMIN_ACCESS_BURST":           "200",
			"OTEL_EXPORTER_OTLP_ENDPOINT":         "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
		if got := secretRef(c, "SECRET_ADMIN_HYDRA_CLIENT_SECRET"); got != "secret-admin-hydra/client-secret" {
			t.Errorf("hydra client secret ref = %q", got)
		}
	})
}

func TestNetworkPolicyAdmitsTraefikOnBothListenersAndPrometheusOnTheScrapePortOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "secret-admin" {
		t.Errorf("podSelector = %v, want app=secret-admin", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress (egress reaches Postgres, IAM, Hydra and audit-writer)", np.Spec.PolicyTypes)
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
		"SECRET_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"SECRET_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"SECRET_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}
