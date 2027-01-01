// Package auditwriterchart holds the Helm chart that deploys audit-writer (the
// Audit Log Service's ingest process, ADR-0048) into the Platform cluster and a
// test that guards its required wiring: the ingest and metrics listeners, the
// ClickHouse and Postgres credentials, the ingest token verification settings,
// and the explicit insert quorum.
package auditwriterchart

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var requiredSets = map[string]string{
	"image.repository":                    "registry.example/minerva/audit-writer",
	"image.tag":                           "v0.0.1",
	"clickhouse.runtimeDsnSecretRef.name": "audit-clickhouse",
	"clickhouse.runtimeDsnSecretRef.key":  "runtime-dsn",
	"database.urlSecretRef.name":          "audit-database",
	"database.urlSecretRef.key":           "url",
	"jwt.jwksURL":                         "http://hydra-public.hydra.svc.cluster.local:4444/.well-known/jwks.json",
	"jwt.issuer":                          "https://platform.example.com/",
	"clickhouse.insertQuorum":             "2",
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
	TerminationGracePeriodSeconds *int   `yaml:"terminationGracePeriodSeconds"`
	SecurityContext               struct {
		RunAsNonRoot *bool `yaml:"runAsNonRoot"`
	} `yaml:"securityContext"`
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
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Replicas int `yaml:"replicas"`
		Ports    []struct {
			Name string `yaml:"name"`
			Port int    `yaml:"port"`
		} `yaml:"ports"`
		Template podTemplate `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "audit-writer", ".", "--namespace", "audit"}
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
				t.Fatalf("rendered without %s; audit-writer would refuse to start or would run with an unintended quorum", key)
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
	if c.Image != "registry.example/minerva/audit-writer:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestServiceExposesIngestAndMetricsAtTheirProcessPorts(t *testing.T) {
	// Arrange / Act
	objs := render(t, baseSets())
	svc := find(t, objs, "Service")
	env := envMap(deploymentContainer(t, objs))

	// Assert
	got := map[string]int{}
	for _, p := range svc.Spec.Ports {
		got[p.Name] = p.Port
	}
	if got["grpc"] != 9096 || got["metrics"] != 8087 || len(got) != 2 {
		t.Errorf("ports = %+v, want grpc=9096 metrics=8087", got)
	}
	if env["AUDIT_WRITER_GRPC_ADDR"] != ":9096" || env["AUDIT_WRITER_METRICS_ADDR"] != ":8087" {
		t.Errorf("listener addrs = %q / %q must match the Service ports",
			env["AUDIT_WRITER_GRPC_ADDR"], env["AUDIT_WRITER_METRICS_ADDR"])
	}
}

func TestPodsCarryTheLabelAuditNetworkPoliciesSelects(t *testing.T) {
	// deploy/helm/audit-network-policies selects audit-writer's Pods by this label
	// and admits ingest only from the sender labels. A Pod without it would be
	// outside the policy, or the policy would isolate nothing.
	// Arrange / Act
	labels := find(t, render(t, baseSets()), "Deployment").Spec.Template.Metadata.Labels

	// Assert
	if labels["app.kubernetes.io/name"] != "audit-writer" {
		t.Errorf("pod labels = %v, want app.kubernetes.io/name=audit-writer", labels)
	}
}

func TestRunsTwoReplicas(t *testing.T) {
	if got := find(t, render(t, baseSets()), "Deployment").Spec.Replicas; got != 2 {
		t.Errorf("replicas = %d, want 2", got)
	}
}

func TestTerminationGracePeriodCoversTheShutdownBudget(t *testing.T) {
	// audit-writer drains in-flight batches for 20s, then flushes telemetry for
	// 5s; a SIGKILL inside that window would drop unflushed audit events.
	const drainAndFlushSeconds = 10 + 25 // with the preStop wait

	// Arrange / Act
	grace := find(t, render(t, baseSets()), "Deployment").Spec.Template.Spec.TerminationGracePeriodSeconds

	// Assert
	if grace == nil || *grace < drainAndFlushSeconds {
		t.Errorf("terminationGracePeriodSeconds = %v, want at least %d", grace, drainAndFlushSeconds)
	}
}

func TestSecretsAndIngestTokenSettingsReachTheProcess(t *testing.T) {
	// Arrange / Act
	c := deploymentContainer(t, render(t, baseSets()))
	env := envMap(c)

	// Assert
	if got := secretRef(c, "AUDIT_CLICKHOUSE_DSN"); got != "audit-clickhouse/runtime-dsn" {
		t.Errorf("ClickHouse DSN = %q, want audit-clickhouse/runtime-dsn from a secretKeyRef", got)
	}
	if got := secretRef(c, "AUDIT_WRITER_DATABASE_URL"); got != "audit-database/url" {
		t.Errorf("database URL = %q, want audit-database/url from a secretKeyRef", got)
	}
	for name, want := range map[string]string{
		"AUDIT_WRITER_JWKS_URL":      "http://hydra-public.hydra.svc.cluster.local:4444/.well-known/jwks.json",
		"AUDIT_WRITER_JWT_ISSUER":    "https://platform.example.com/",
		"AUDIT_WRITER_INSERT_QUORUM": "2",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
}

func TestClickHouseMigrationCredentialsAreNotRendered(t *testing.T) {
	// audit-writer's ClickHouse user has INSERT and SELECT only; DDL and pruning
	// belong to other credentials (audit-log-design.md 4.4節).
	env := envMap(deploymentContainer(t, render(t, baseSets())))
	for _, name := range []string{"AUDIT_CLICKHOUSE_MIGRATE_DSN", "AUDIT_CLICKHOUSE_PRUNE_DSN"} {
		if _, ok := env[name]; ok {
			t.Errorf("%s must not reach audit-writer", name)
		}
	}
}

func TestNoMigrationJobIsRenderedBecauseTheWriterHasNoMigrateCommand(t *testing.T) {
	if has(render(t, baseSets()), "Job") {
		t.Error("audit-writer has no migrate subcommand; the schema is applied by audit-admin's migrate Job")
	}
}

func TestPprofIsNeverExposedByTheChart(t *testing.T) {
	// /debug/pprof reveals runtime internals; it is for a local load-test session only.
	env := envMap(deploymentContainer(t, render(t, baseSets())))
	if _, ok := env["AUDIT_WRITER_PPROF_ENABLED"]; ok {
		t.Error("AUDIT_WRITER_PPROF_ENABLED must not be rendered")
	}
}

func TestNoNetworkPolicyIsRenderedBecauseIngestIsRestrictedByAuditNetworkPolicies(t *testing.T) {
	// A policy here would either duplicate the sender list in
	// deploy/helm/audit-network-policies (and drift from it) or isolate ingest
	// from every sender.
	if has(render(t, baseSets()), "NetworkPolicy") {
		t.Error("audit-writer's ingress is restricted by deploy/helm/audit-network-policies; this chart must not render a second policy")
	}
}

func TestOptionalSettingsAreAbsentUnlessSetAndAppearWhenSet(t *testing.T) {
	optional := []string{
		"AUDIT_WRITER_JWT_AUDIENCE", "AUDIT_WRITER_INTERNAL_PROJECT_ID",
		"AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE", "AUDIT_WRITER_SHUTDOWN_TIMEOUT",
		"AUDIT_WRITER_MAX_BATCH_EVENTS", "AUDIT_WRITER_BATCH_MAX_WAIT",
		"AUDIT_WRITER_MAX_EVENTS_PER_REQUEST", "AUDIT_WRITER_RATE_LIMIT_EVENTS_PER_SECOND",
		"AUDIT_WRITER_RATE_LIMIT_BURST", "OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	t.Run("unset", func(t *testing.T) {
		env := envMap(deploymentContainer(t, render(t, baseSets())))
		for _, name := range optional {
			if _, ok := env[name]; ok {
				t.Errorf("%s is set by default; the process default must apply", name)
			}
		}
	})
	t.Run("set", func(t *testing.T) {
		sets := withSets(map[string]string{
			"jwt.audience":                    "minerva-audit-ingest",
			"config.internalProjectID":        "00000000-0000-0000-0000-000000000000",
			"config.grpcMaxConnectionAge":     "5m",
			"config.shutdownTimeout":          "20s",
			"config.maxBatchEvents":           "5000",
			"config.batchMaxWait":             "50ms",
			"config.maxEventsPerRequest":      "1000",
			"config.rateLimitEventsPerSecond": "5000",
			"config.rateLimitBurst":           "10000",
			"otlpEndpoint":                    "http://otel-collector:4318",
		})
		env := envMap(deploymentContainer(t, render(t, sets)))
		for name, want := range map[string]string{
			"AUDIT_WRITER_JWT_AUDIENCE":                 "minerva-audit-ingest",
			"AUDIT_WRITER_INTERNAL_PROJECT_ID":          "00000000-0000-0000-0000-000000000000",
			"AUDIT_WRITER_GRPC_MAX_CONNECTION_AGE":      "5m",
			"AUDIT_WRITER_SHUTDOWN_TIMEOUT":             "20s",
			"AUDIT_WRITER_MAX_BATCH_EVENTS":             "5000",
			"AUDIT_WRITER_BATCH_MAX_WAIT":               "50ms",
			"AUDIT_WRITER_MAX_EVENTS_PER_REQUEST":       "1000",
			"AUDIT_WRITER_RATE_LIMIT_EVENTS_PER_SECOND": "5000",
			"AUDIT_WRITER_RATE_LIMIT_BURST":             "10000",
			"OTEL_EXPORTER_OTLP_ENDPOINT":               "http://otel-collector:4318",
		} {
			if env[name] != want {
				t.Errorf("%s = %q, want %q", name, env[name], want)
			}
		}
	})
}
