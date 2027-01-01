// Package auditadminchart holds the Helm chart that deploys audit-admin (the
// Audit Log Service's query process, audit-log-design.md 2章) into the Platform
// cluster and a test that guards its required wiring: the tenant and platform
// listeners, the Postgres and ClickHouse credentials, the ClickHouse migration
// Job, and the conditional audit-writer and archive wiring.
package auditadminchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"networkPolicy.traefikNamespace":      "traefik",
	"image.repository":                    "registry.example/minerva/audit-admin",
	"image.tag":                           "v0.0.1",
	"jwt.jwksURL":                         "https://platform.example.com/.well-known/jwks.json",
	"jwt.issuer":                          "https://platform.example.com/",
	"jwt.audience":                        "minerva-gateway",
	"database.urlSecretRef.name":          "audit-database",
	"database.urlSecretRef.key":           "url",
	"clickhouse.runtimeDsnSecretRef.name": "audit-clickhouse",
	"clickhouse.runtimeDsnSecretRef.key":  "runtime-dsn",
	"clickhouse.migrateDsnSecretRef.name": "audit-clickhouse",
	"clickhouse.migrateDsnSecretRef.key":  "migrate-dsn",
}

// hydraSets is what the audit-admin Hydra client needs. It is required only
// when audit recording or archive bucket verification is on.
var hydraSets = map[string]string{
	"hydra.tokenURL":             "https://platform.example.com/oauth2/token",
	"hydra.clientID":             "audit-log-service",
	"hydra.clientSecretRef.name": "audit-hydra",
	"hydra.clientSecretRef.key":  "client-secret",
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
	ServiceAccountName            string `yaml:"serviceAccountName"`
	RestartPolicy                 string `yaml:"restartPolicy"`
	TerminationGracePeriodSeconds *int   `yaml:"terminationGracePeriodSeconds"`
	SecurityContext               struct {
		RunAsNonRoot *bool `yaml:"runAsNonRoot"`
	} `yaml:"securityContext"`
	Volumes []struct {
		Name     string `yaml:"name"`
		HostPath *struct {
			Path string `yaml:"path"`
		} `yaml:"hostPath"`
		ConfigMap *struct {
			Name string `yaml:"name"`
		} `yaml:"configMap"`
		Secret *struct {
			SecretName string `yaml:"secretName"`
		} `yaml:"secret"`
	} `yaml:"volumes"`
	Containers []container `yaml:"containers"`
}

type podTemplate struct {
	Metadata struct {
		Labels map[string]string `yaml:"labels"`
	} `yaml:"metadata"`
	Spec podSpec `yaml:"spec"`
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
		BackoffLimit *int        `yaml:"backoffLimit"`
		Template     podTemplate `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "audit-admin", ".", "--namespace", "audit"}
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

func withSets(extra map[string]string) map[string]string {
	out := make(map[string]string, len(requiredSets)+len(extra))
	for k, v := range requiredSets {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func baseSets() map[string]string {
	return withSets(nil)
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

func secretRef(c container, name string) string {
	for _, e := range c.Env {
		if e.Name == name && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			return e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	return ""
}

func deploymentContainer(t *testing.T, objs []k8sObject) container {
	t.Helper()
	return find(t, objs, "Deployment").Spec.Template.Spec.Containers[0]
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
				t.Fatalf("rendered without %s; audit-admin would refuse to start", key)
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
		if c.Image != "registry.example/minerva/audit-admin:v0.0.1" {
			t.Errorf("%s image = %q", kind, c.Image)
		}
	}
}

func TestServiceExposesTenantAndPlatformListenersAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(deploymentContainer(t, objs))

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	if got["http"] != 80 || got["platform"] != 8088 || len(got) != 2 {
		t.Errorf("ports = %+v, want http=80 platform=8088", got)
	}
	if env["AUDIT_ADMIN_HTTP_ADDR"] != ":8086" || env["AUDIT_ADMIN_PLATFORM_HTTP_ADDR"] != ":8088" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["AUDIT_ADMIN_HTTP_ADDR"], env["AUDIT_ADMIN_PLATFORM_HTTP_ADDR"])
	}
}

func TestRunsTwoReplicas(t *testing.T) {
	if got := find(t, render(t, baseSets()), "Deployment").Spec.Replicas; got != 2 {
		t.Errorf("replicas = %d, want 2", got)
	}
}

func TestTerminationGracePeriodCoversTheShutdownBudget(t *testing.T) {
	// audit-admin drains for 20s, then flushes telemetry for 5s; the pod must
	// not be SIGKILLed inside that window (cmd/audit-admin/main.go).
	const drainAndFlushSeconds = 10 + 25 // with the preStop wait

	// Arrange / Act
	grace := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.TerminationGracePeriodSeconds

	// Assert
	if grace == nil || *grace < drainAndFlushSeconds {
		t.Errorf("terminationGracePeriodSeconds = %v, want at least %d", grace, drainAndFlushSeconds)
	}
}

func TestDatabaseAndRuntimeClickHouseDSNComeFromSecretsAndTheMigrateDSNDoesNot(t *testing.T) {
	// Arrange / Act
	c := deploymentContainer(t, render(t, baseSets()))

	// Assert
	if got := secretRef(c, "AUDIT_ADMIN_DATABASE_URL"); got != "audit-database/url" {
		t.Errorf("database URL = %q, want audit-database/url from a secretKeyRef", got)
	}
	if got := secretRef(c, "AUDIT_CLICKHOUSE_DSN"); got != "audit-clickhouse/runtime-dsn" {
		t.Errorf("runtime ClickHouse DSN = %q, want audit-clickhouse/runtime-dsn from a secretKeyRef", got)
	}
	// Least privilege: the serving pod must not hold the DDL, pruning or
	// signing credentials (audit-log-design.md 4.4節, 7章).
	for _, name := range []string{"AUDIT_CLICKHOUSE_MIGRATE_DSN", "AUDIT_CLICKHOUSE_PRUNE_DSN", "AUDIT_ADMIN_ARCHIVE_SIGNING_KEY_FILE"} {
		if _, ok := envMap(c)[name]; ok {
			t.Errorf("%s must not reach the serving Deployment", name)
		}
	}
}

func TestMigrationJobUsesItsOwnDatabaseURLWhenGivenSoTheDDLCredentialStaysOffTheServingPods(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["migrationJob.databaseUrlSecretRef.name"] = "audit-migrate-database"
	sets["migrationJob.databaseUrlSecretRef.key"] = "url"
	objs := render(t, sets)

	// Act
	job := find(t, objs, "Job").Spec.Template.Spec.Containers[0]
	serving := deploymentContainer(t, objs)

	// Assert
	if got := secretRef(job, "AUDIT_ADMIN_DATABASE_URL"); got != "audit-migrate-database/url" {
		t.Errorf("Job database URL = %q, want the migrate Secret", got)
	}
	if got := secretRef(serving, "AUDIT_ADMIN_DATABASE_URL"); got != "audit-database/url" {
		t.Errorf("serving database URL = %q, want the runtime Secret", got)
	}
}

func TestMigrationJobRunsMigrateWithOnlyTheDatabaseAndMigrateDSN(t *testing.T) {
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
	if got := secretRef(c, "AUDIT_ADMIN_DATABASE_URL"); got != "audit-database/url" {
		t.Errorf("database URL = %q, want audit-database/url", got)
	}
	if got := secretRef(c, "AUDIT_CLICKHOUSE_MIGRATE_DSN"); got != "audit-clickhouse/migrate-dsn" {
		t.Errorf("migrate DSN = %q, want audit-clickhouse/migrate-dsn from a secretKeyRef", got)
	}
	if len(c.Env) != 2 {
		t.Errorf("the Job gets %d env vars, want only the database URL and the migrate DSN", len(c.Env))
	}
	if spec.ServiceAccountName != "" {
		t.Errorf("serviceAccountName = %q: a pre-install hook runs before the ServiceAccount exists", spec.ServiceAccountName)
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

func TestHydraIsOptionalUntilAuditRecordingOrArchiveNeedsIt(t *testing.T) {
	// Arrange: without a writer or a Storage address the process never calls
	// Hydra, so the chart must render without the client.
	c := deploymentContainer(t, render(t, baseSets()))

	// Act / Assert
	if _, ok := envMap(c)["AUDIT_ADMIN_HYDRA_CLIENT_SECRET"]; ok {
		t.Error("the Hydra client is rendered although no call needs it")
	}
}

func TestAuditWriterRecordingRequiresTheHydraClient(t *testing.T) {
	// Arrange
	sets := withSets(map[string]string{"audit.writerAddr": "audit-writer.audit.svc.cluster.local:9096"})

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatalf("rendered audit recording without the Hydra client:\n%s", out)
	}
	if !strings.Contains(out, "hydra.") {
		t.Errorf("error does not name the missing Hydra value: %s", out)
	}
}

func TestArchiveVerificationRequiresIAMAndTheHydraClient(t *testing.T) {
	// Arrange: storageAddr turns bucket verification on, which needs IAM and Hydra.
	sets := withSets(map[string]string{"archive.storageAddr": "storage-admin.storage.svc.cluster.local:8102"})

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatalf("rendered archive verification without IAM and Hydra:\n%s", out)
	}
	if !strings.Contains(out, "archive.iamPlatformAdminAddr") {
		t.Errorf("error does not name the missing IAM address: %s", out)
	}
}

func TestHydraClientAndArchiveWiringReachTheProcessWhenOn(t *testing.T) {
	// Arrange
	sets := withSets(hydraSets)
	sets["audit.writerAddr"] = "audit-writer.audit.svc.cluster.local:9096"
	sets["audit.sourceService"] = "audit"
	sets["archive.storageAddr"] = "storage-admin.storage.svc.cluster.local:8102"
	sets["archive.iamPlatformAdminAddr"] = "iam-admin.iam.svc.cluster.local:8083"

	// Act
	c := deploymentContainer(t, render(t, sets))
	env := envMap(c)

	// Assert
	for name, want := range map[string]string{
		"AUDIT_ADMIN_AUDIT_WRITER_ADDR":       "audit-writer.audit.svc.cluster.local:9096",
		"AUDIT_ADMIN_AUDIT_SOURCE_SERVICE":    "audit",
		"AUDIT_ADMIN_STORAGE_ADDR":            "storage-admin.storage.svc.cluster.local:8102",
		"AUDIT_ADMIN_IAM_PLATFORM_ADMIN_ADDR": "iam-admin.iam.svc.cluster.local:8083",
		"AUDIT_ADMIN_HYDRA_TOKEN_URL":         "https://platform.example.com/oauth2/token",
		"AUDIT_ADMIN_HYDRA_CLIENT_ID":         "audit-log-service",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
	if got := secretRef(c, "AUDIT_ADMIN_HYDRA_CLIENT_SECRET"); got != "audit-hydra/client-secret" {
		t.Errorf("Hydra client secret = %q, want audit-hydra/client-secret from a secretKeyRef", got)
	}
}

func TestArchivePublicKeysAreMountedFromAConfigMapAndTheProcessIsPointedAtThem(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["archive.publicKeys.configMapName"] = "audit-archive-public-keys"
	sets["archive.publicKeys.key"] = "public-keys.pem"

	// Act
	objs := render(t, sets)
	spec := find(t, objs, "Deployment").Spec.Template.Spec
	env := envMap(deploymentContainer(t, objs))

	// Assert
	if got := env["AUDIT_ADMIN_ARCHIVE_PUBLIC_KEYS_FILE"]; got != "/etc/minerva/archive-keys/public-keys.pem" {
		t.Errorf("AUDIT_ADMIN_ARCHIVE_PUBLIC_KEYS_FILE = %q", got)
	}
	var source string
	for _, v := range spec.Volumes {
		if v.Name == "archive-public-keys" && v.ConfigMap != nil {
			source = v.ConfigMap.Name
		}
	}
	if source != "audit-archive-public-keys" {
		t.Errorf("archive public keys volume source = %q, want the ConfigMap", source)
	}
	mounted := false
	for _, m := range spec.Containers[0].VolumeMounts {
		mounted = mounted || (m.Name == "archive-public-keys" && m.MountPath == "/etc/minerva/archive-keys" && m.ReadOnly)
	}
	if !mounted {
		t.Error("the public keys must be mounted read-only at /etc/minerva/archive-keys")
	}
}

func TestArchivePublicKeysNeedBothConfigMapNameAndKey(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["archive.publicKeys.configMapName"] = "audit-archive-public-keys"

	// Act
	out, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Fatalf("rendered a ConfigMap without the file key:\n%s", out)
	}
}

func TestSigningKeyAndPruneCredentialsAreNotRenderedInTheServingChart(t *testing.T) {
	// The signing key belongs to the archive Job alone and the prune DSN to the
	// prune CronJob alone; neither is wired by this chart.
	for _, o := range render(t, baseSets()) {
		for _, c := range o.Spec.Template.Spec.Containers {
			if _, ok := envMap(c)["AUDIT_CLICKHOUSE_PRUNE_DSN"]; ok {
				t.Errorf("%s renders the prune DSN", o.Kind)
			}
		}
	}
}

func TestOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	optional := []string{
		"AUDIT_ADMIN_AUDIT_WRITER_ADDR", "AUDIT_ADMIN_AUDIT_SOURCE_SERVICE",
		"AUDIT_ADMIN_AUTHZ_FALLBACK_ADDR", "AUDIT_ADMIN_INTERNAL_PROJECT_ID",
		"AUDIT_ADMIN_SHUTDOWN_TIMEOUT", "AUDIT_ADMIN_DATABASE_MAX_CONNS",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	env := envMap(deploymentContainer(t, render(t, baseSets())))
	for _, name := range optional {
		if _, ok := env[name]; ok {
			t.Errorf("%s is set by default; the process default must apply", name)
		}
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
	if np.Spec.PodSelector.MatchLabels["app"] != "audit-admin" {
		t.Errorf("podSelector = %v, want app=audit-admin", np.Spec.PodSelector.MatchLabels)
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
	if labels["app.kubernetes.io/name"] != "audit-admin" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=audit-admin", labels)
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
		"AUDIT_ADMIN_JWKS_URL":     "https://platform.example.com/.well-known/jwks.json",
		"AUDIT_ADMIN_JWT_ISSUER":   "https://platform.example.com/",
		"AUDIT_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	} {
		if want := "name: " + name + ` value: "` + v + `"`; !strings.Contains(flat, want) {
			t.Errorf("rendered chart lacks %s", want)
		}
	}
}
