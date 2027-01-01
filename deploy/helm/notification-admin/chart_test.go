// Package notificationadminchart holds the Helm chart that deploys
// notification-admin (Notification Service's query API and platform listener,
// docs/design/notification-service-design.md) into the Platform cluster and a test that
// guards its required wiring: the tenant and platform listeners, the database
// URL and Hydra secrets, the ingest worker address and the Postgres LISTEN
// relay's replica settings.
package notificationadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace": "traefik",
	"image.repository":               "registry.example/minerva/notification-admin",
	"image.tag":                      "v0.0.1",
	"jwt.jwksURL":                    "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                     "https://platform.example.com/",
	"jwt.audience":                   "minerva-gateway",
	"database.urlSecretRef.name":     "notification-database",
	"database.urlSecretRef.key":      "url",
	"config.workerAddr":              "notification-worker.notification:9097",
	"hydra.tokenURL":                 "https://platform.example.com/oauth2/token",
	"hydra.clientID":                 "notification-admin",
	"hydra.clientSecretRef.name":     "notification-admin-hydra",
	"hydra.clientSecretRef.key":      "client-secret",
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
		Template struct {
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
			Spec podSpec `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "notification-admin", ".", "--namespace", "notification"}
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

func deploymentContainer(t *testing.T, sets map[string]string) container {
	t.Helper()
	return find(t, render(t, sets), "Deployment").Spec.Template.Spec.Containers[0]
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
				t.Fatalf("rendered without %s; notification-admin would refuse to start", key)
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
	if c.Image != "registry.example/minerva/notification-admin:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesTraefikHTTPPortAndPlatformListenerOnItsOwnPort(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(find(t, objs, "Deployment").Spec.Template.Spec.Containers[0])

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
		// Port names are capped at 15 characters by the API server.
		if len(p.Name) > 15 {
			t.Errorf("port name %q exceeds 15 characters", p.Name)
		}
	}
	// deploy/helm/traefik/dynamic/routers.yml dials the bare host (port 80) for the tenant
	// API and notification-platform-routers.yml dials :8091 for the platform
	// listener; both must match the Service.
	if got["http"] != 80 || got["platform"] != 8091 || len(got) != 2 {
		t.Errorf("service ports = %v, want http=80 platform=8091", got)
	}
	if env["NOTIFICATION_ADMIN_HTTP_ADDR"] != ":8089" || env["NOTIFICATION_ADMIN_PLATFORM_HTTP_ADDR"] != ":8091" {
		t.Errorf("listener addrs = %q / %q", env["NOTIFICATION_ADMIN_HTTP_ADDR"], env["NOTIFICATION_ADMIN_PLATFORM_HTTP_ADDR"])
	}
}

func TestRunsTwoReplicasForAPIAvailability(t *testing.T) {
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
		"NOTIFICATION_ADMIN_WORKER_ADDR":     "notification-worker.notification:9097",
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL": "https://platform.example.com/oauth2/token",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID": "notification-admin",
		"IAM_NODEAGENT_SOCKET_PATH":          "/var/run/minerva/authz.sock",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "NOTIFICATION_ADMIN_DATABASE_URL"); got != "notification-database/url" {
		t.Errorf("database URL must come from a secretKeyRef, got %q", got)
	}
	if got := secretRef(c, "NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET"); got != "notification-admin-hydra/client-secret" {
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

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"NOTIFICATION_ADMIN_NOTIFICATION_SOURCE_SERVICE", "NOTIFICATION_ADMIN_DATABASE_MAX_CONNS",
		"NOTIFICATION_ADMIN_SHUTDOWN_TIMEOUT", "NOTIFICATION_ADMIN_AUTHZ_FALLBACK_ADDR",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
	}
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
		sets["config.notificationSourceService"] = "notification"
		sets["config.databaseMaxConns"] = "8"
		sets["config.shutdownTimeout"] = "25s"
		sets["authz.fallbackAddr"] = "iam-authz.paas-system:9095"
		sets["otlpEndpoint"] = "http://otel-collector:4318"
		env := envMap(deploymentContainer(t, sets))
		for name, want := range map[string]string{
			"NOTIFICATION_ADMIN_NOTIFICATION_SOURCE_SERVICE": "notification",
			"NOTIFICATION_ADMIN_DATABASE_MAX_CONNS":          "8",
			"NOTIFICATION_ADMIN_SHUTDOWN_TIMEOUT":            "25s",
			"NOTIFICATION_ADMIN_AUTHZ_FALLBACK_ADDR":         "iam-authz.paas-system:9095",
			"OTEL_EXPORTER_OTLP_ENDPOINT":                    "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}

// LISTEN must bypass the Pooler (docs/architecture/scalability-design.md 4.2): the
// dedicated URL is opt-in and comes from a Secret, never a value.
func TestListenDatabaseURLIsAbsentUnlessItsSecretIsGiven(t *testing.T) {
	const name = "NOTIFICATION_ADMIN_LISTEN_DATABASE_URL"
	if got := secretRef(deploymentContainer(t, baseSets()), name); got != "" {
		t.Errorf("%s = %q by default, want unset", name, got)
	}
	sets := baseSets()
	sets["database.listenUrlSecretRef.name"] = "notification-listen-database"
	sets["database.listenUrlSecretRef.key"] = "url"
	if got := secretRef(deploymentContainer(t, sets), name); got != "notification-listen-database/url" {
		t.Errorf("%s = %q, want notification-listen-database/url", name, got)
	}
}

func TestMigrationJobRunsBeforeTheReplicasWithOnlyTheDatabaseURL(t *testing.T) {
	// Arrange / Act
	job := find(t, render(t, baseSets()), "Job")
	spec := job.Spec.Template.Spec
	c := spec.Containers[0]

	// Assert
	if got := job.Metadata.Annotations["helm.sh/hook"]; got != "pre-install,pre-upgrade" {
		t.Errorf("helm.sh/hook = %q, want pre-install,pre-upgrade", got)
	}
	if len(c.Args) != 1 || c.Args[0] != "migrate" {
		t.Errorf("args = %v, want [migrate]", c.Args)
	}
	if c.Image != deploymentContainer(t, baseSets()).Image {
		t.Errorf("image = %q, want the serving image", c.Image)
	}
	if got := secretRef(c, "NOTIFICATION_ADMIN_DATABASE_URL"); got == "" {
		t.Error("database URL must come from a secretKeyRef")
	}
	if len(c.Env) != 1 {
		t.Errorf("env = %+v; the Job must receive nothing but the database URL", c.Env)
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Error("container must use a read-only root filesystem")
	}
}

func TestMigrationJobUsesItsOwnDatabaseURLWhenGivenSoTheDDLCredentialStaysOffTheServingPods(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["migrationJob.databaseUrlSecretRef.name"] = "notification-migrate-database"
	sets["migrationJob.databaseUrlSecretRef.key"] = "url"

	// Act
	job := find(t, render(t, sets), "Job").Spec.Template.Spec.Containers[0]
	serving := deploymentContainer(t, sets)

	// Assert
	if got := secretRef(job, "NOTIFICATION_ADMIN_DATABASE_URL"); got != "notification-migrate-database/url" {
		t.Errorf("Job database URL = %q, want the migrate Secret", got)
	}
	if got := secretRef(serving, "NOTIFICATION_ADMIN_DATABASE_URL"); got == "notification-migrate-database/url" {
		t.Errorf("serving database URL = %q, must stay on the runtime Secret", got)
	}
}

func TestNetworkPolicyAdmitsTraefikOnBothListenersAndPrometheusOnTheTenantPortOnly(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["networkPolicy.traefikNamespace"] = "traefik"
	sets["networkPolicy.prometheusNamespace"] = "monitoring"

	// Act
	np := find(t, render(t, sets), "NetworkPolicy")

	// Assert
	if np.Spec.PodSelector.MatchLabels["app"] != "notification-admin" {
		t.Errorf("podSelector = %v, want app=notification-admin", np.Spec.PodSelector.MatchLabels)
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
	want := map[string]string{"traefik": "http,platform", "monitoring": "http"}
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
	if labels["app.kubernetes.io/name"] != "notification-admin" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=notification-admin", labels)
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
		"NOTIFICATION_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"NOTIFICATION_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"NOTIFICATION_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}

func TestDestinationKeysAndAuditAreOffUnlessConfigured(t *testing.T) {
	// Arrange
	c := deploymentContainer(t, baseSets())

	// Act
	env := envMap(c)

	// Assert
	for _, name := range []string{"NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF", "NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR", "NOTIFICATION_ADMIN_AUDIT_SOURCE_SERVICE"} {
		if _, ok := env[name]; ok {
			t.Errorf("%s is set by default", name)
		}
	}
}

func TestDestinationKeyRefAndItsSecretAreWiredWhenConfigured(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["secretEncryptionKeyRef"] = "k1=env:NOTIFICATION_MASTER_KEY"
	sets["secretEnv[0].name"] = "NOTIFICATION_MASTER_KEY"
	sets["secretEnv[0].secretRef.name"] = "notification-master-key"
	sets["secretEnv[0].secretRef.key"] = "key"
	sets["audit.writerAddr"] = "audit-writer.audit:9098"

	// Act
	c := deploymentContainer(t, sets)

	// Assert
	env := envMap(c)
	if env["NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF"] != "k1=env:NOTIFICATION_MASTER_KEY" {
		t.Errorf("key ref = %q", env["NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF"])
	}
	if got := secretRef(c, "NOTIFICATION_MASTER_KEY"); got != "notification-master-key/key" {
		t.Errorf("master key secret ref = %q", got)
	}
	if env["NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR"] != "audit-writer.audit:9098" {
		t.Errorf("audit writer addr = %q", env["NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR"])
	}
}
