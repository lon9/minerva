// Package meteringadminchart holds the Helm chart that deploys metering-admin
// (Metering Service, ADR-0123) into the Platform cluster and a test that guards
// its required wiring: the tenant and internal listeners, the database URL and
// Hydra secrets, the per-source usage addresses and the migration Job.
package meteringadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace":  "traefik",
	"image.repository":                "registry.example/minerva/metering-admin",
	"image.tag":                       "v0.0.1",
	"jwt.jwksURL":                     "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                      "https://platform.example.com/",
	"jwt.audience":                    "minerva-gateway",
	"database.urlSecretRef.name":      "metering-database",
	"database.urlSecretRef.key":       "url",
	"config.projectPlatformAdminAddr": "http://project-admin.paas-system:8113",
	"hydra.tokenURL":                  "https://platform.example.com/oauth2/token",
	"hydra.clientID":                  "metering-admin",
	"hydra.clientSecretRef.name":      "metering-admin-hydra",
	"hydra.clientSecretRef.key":       "client-secret",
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
	ServiceAccountName string `yaml:"serviceAccountName"`
	RestartPolicy      string `yaml:"restartPolicy"`
	SecurityContext    struct {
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
	args := []string{"template", "metering-admin", ".", "--namespace", "paas-system"}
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
	for key := range requiredSets {
		t.Run(key, func(t *testing.T) {
			// Arrange
			sets := baseSets()
			delete(sets, key)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered without %s; metering-admin would refuse to start", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRunsNonRootWithReadOnlyRootFilesystem(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())

	// Assert
	for _, kind := range []string{"Deployment", "Job"} {
		spec := find(t, objs, kind).Spec.Template.Spec
		c := spec.Containers[0]
		if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
			t.Errorf("%s pod must set runAsNonRoot", kind)
		}
		if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
			t.Errorf("%s container must disable privilege escalation", kind)
		}
		if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
			t.Errorf("%s container must use a read-only root filesystem", kind)
		}
		if c.Image != "registry.example/minerva/metering-admin:v0.0.1" {
			t.Errorf("%s image = %q", kind, c.Image)
		}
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
	// Port names are capped at 15 characters by the API server.
	if got["http"] != 8123 || got["svc-operator"] != 8124 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=8123 svc-operator=8124", got)
	}
	if env["METERING_ADMIN_HTTP_ADDR"] != ":8123" || env["METERING_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"] != ":8124" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["METERING_ADMIN_HTTP_ADDR"], env["METERING_ADMIN_SERVICE_OPERATOR_HTTP_ADDR"])
	}
}

func TestRunsTwoReplicasSoTheLeaderLockHasAStandby(t *testing.T) {
	if got := find(t, render(t, baseSets()), "Deployment").Spec.Replicas; got != 2 {
		t.Errorf("replicas = %d, want 2", got)
	}
}

func TestRequiredConfigAndSecretsReachTheProcess(t *testing.T) {
	// Arrange / Act
	c := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.Containers[0]
	env := envMap(c)

	// Assert
	for name, want := range map[string]string{
		"METERING_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR": "http://project-admin.paas-system:8113",
		"METERING_ADMIN_HYDRA_TOKEN_URL":             "https://platform.example.com/oauth2/token",
		"METERING_ADMIN_HYDRA_CLIENT_ID":             "metering-admin",
		"IAM_NODEAGENT_SOCKET_PATH":                  "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "METERING_ADMIN_DATABASE_URL"); got != "metering-database/url" {
		t.Errorf("database URL must come from a secretKeyRef, got %q", got)
	}
	if got := secretRef(c, "METERING_ADMIN_HYDRA_CLIENT_SECRET"); got != "metering-admin-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", got)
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

func TestSourceAddressesBecomeOneEnvVarEachAndNothingElse(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["sources.build"] = "http://traefik.traefik:8000"
	sets["sources.workloadobs"] = "http://traefik.traefik:8001"

	// Act
	env := envMap(find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	if env["METERING_ADMIN_BUILD_USAGE_ADDR"] != "http://traefik.traefik:8000" ||
		env["METERING_ADMIN_WORKLOADOBS_USAGE_ADDR"] != "http://traefik.traefik:8001" {
		t.Errorf("source addresses not rendered: %v", env)
	}
	for _, name := range []string{"METERING_ADMIN_REGISTRY_USAGE_ADDR", "METERING_ADMIN_STORAGE_USAGE_ADDR", "METERING_ADMIN_DATABASE_USAGE_ADDR", "METERING_ADMIN_APPLICATION_USAGE_ADDR"} {
		if _, ok := env[name]; ok {
			t.Errorf("%s is set although its source has no address (the source is then skipped)", name)
		}
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"METERING_ADMIN_AUDIT_WRITER_ADDR", "METERING_ADMIN_AUDIT_SOURCE_SERVICE",
		"METERING_ADMIN_AUTHZ_FALLBACK_ADDR", "METERING_ADMIN_TICK_INTERVAL",
		"METERING_ADMIN_BACKFILL_HORIZON", "METERING_ADMIN_LATE_WINDOW",
		"METERING_ADMIN_SHUTDOWN_TIMEOUT", "OTEL_EXPORTER_OTLP_ENDPOINT",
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
		sets["audit.writerAddr"] = "audit-writer.paas-system:9097"
		sets["audit.sourceService"] = "metering"
		sets["authz.fallbackAddr"] = "iam-authz.paas-system:9095"
		sets["config.tickInterval"] = "10m"
		sets["config.backfillHorizon"] = "72h"
		sets["config.lateWindow"] = "3h"
		sets["config.shutdownTimeout"] = "30s"
		sets["otlpEndpoint"] = "http://otel-collector:4318"
		env := envMap(find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0])
		for name, want := range map[string]string{
			"METERING_ADMIN_AUDIT_WRITER_ADDR":    "audit-writer.paas-system:9097",
			"METERING_ADMIN_AUDIT_SOURCE_SERVICE": "metering",
			"METERING_ADMIN_AUTHZ_FALLBACK_ADDR":  "iam-authz.paas-system:9095",
			"METERING_ADMIN_TICK_INTERVAL":        "10m",
			"METERING_ADMIN_BACKFILL_HORIZON":     "72h",
			"METERING_ADMIN_LATE_WINDOW":          "3h",
			"METERING_ADMIN_SHUTDOWN_TIMEOUT":     "30s",
			"OTEL_EXPORTER_OTLP_ENDPOINT":         "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}

func TestMigrationJobRunsBeforeInstallAndUpgradeWithOnlyTheDatabaseURL(t *testing.T) {
	// Arrange / Act
	job := find(t, render(t, baseSets()), "Job")
	spec := job.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if got := job.Metadata.Annotations["helm.sh/hook"]; got != "pre-install,pre-upgrade" {
		t.Errorf("helm.sh/hook = %q, want pre-install,pre-upgrade", got)
	}
	if got := job.Metadata.Annotations["helm.sh/hook-delete-policy"]; !strings.Contains(got, "before-hook-creation") {
		t.Errorf("hook-delete-policy = %q, want before-hook-creation so a rerun replaces the old Job", got)
	}
	if strings.Join(c.Args, " ") != "migrate" {
		t.Errorf("args = %v, want [migrate]", c.Args)
	}
	if spec.RestartPolicy != "Never" {
		t.Errorf("restartPolicy = %q, want Never", spec.RestartPolicy)
	}
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit > 3 {
		t.Errorf("backoffLimit = %v, want a small bound: a bad migration must fail the release, not retry for long", job.Spec.BackoffLimit)
	}
	if got := secretRef(c, "METERING_ADMIN_DATABASE_URL"); got != "metering-database/url" {
		t.Errorf("database URL = %q, want metering-database/url", got)
	}
	if len(c.Env) != 1 {
		t.Errorf("the Job gets %d env vars, want only the database URL", len(c.Env))
	}
	if spec.ServiceAccountName != "" {
		t.Errorf("serviceAccountName = %q: a pre-install hook runs before the ServiceAccount exists", spec.ServiceAccountName)
	}
}

func TestNetworkPolicyAdmitsTraefikOnBothListenersAndPrometheusOnTheScrapePortOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "metering-admin" {
		t.Errorf("podSelector = %v, want app=metering-admin", np.Spec.PodSelector.MatchLabels)
	}
	if len(np.Spec.PolicyTypes) != 1 || np.Spec.PolicyTypes[0] != "Ingress" {
		t.Errorf("policyTypes = %v, want only Ingress (egress reaches IAM, Project, Hydra and the sources)", np.Spec.PolicyTypes)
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
		"METERING_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"METERING_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"METERING_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}
