// Package orchestratorchart holds the Helm chart that deploys the Orchestrator
// into a workload cluster (ADR-0097: controllers run inside each workload
// cluster) and a test that guards its required wiring, its fixed
// single-replica posture.
package orchestratorchart

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/lon9/minerva/deploy/helm/internal/caassert"
)

// requiredSets are the values the chart refuses to render without. The
// Orchestrator has no defaults for them (a wrong network setting silently
// blocks or over-opens tenant traffic, ADR-0081), so neither does the chart.
var requiredSets = map[string]string{
	"image.repository":                "registry.example/minerva/orchestrator",
	"image.tag":                       "v0.0.1",
	"config.traefikNamespace":         "traefik",
	"config.egressDenyCIDRs":          "{10.0.0.0/8,192.168.0.0/16}",
	"config.storageNamespace":         "seaweedfs",
	"config.storagePodLabels.app":     "seaweedfs-s3",
	"config.storagePort":              "8333",
	"config.gatewayPort":              "443",
	"config.gatewayURL":               "https://api.example.com",
	"config.podSecurityVersion":       "v1.34",
	"config.workloadIdentityAudience": "minerva-workload",
	"config.appsBaseDomain":           "c1.apps.example.com",
	// The subject each Secret-reading controller appears as (IMP-14); one entry per
	// orchestrator.SecretReaderServices.
	"config.secretReaders.build-controller.kind":      "ServiceAccount",
	"config.secretReaders.build-controller.namespace": "build",
	"config.secretReaders.build-controller.name":      "build-controller",
	"config.secretReaders.config-admin.kind":          "User",
	"config.secretReaders.config-admin.name":          "platform:system:serviceaccount:config:config-admin",
	"config.secretReaders.database-admin.kind":        "ServiceAccount",
	"config.secretReaders.database-admin.namespace":   "database",
	"config.secretReaders.database-admin.name":        "database-admin",
	"config.secretReaders.kv-admin.kind":              "ServiceAccount",
	"config.secretReaders.kv-admin.namespace":         "kv",
	"config.secretReaders.kv-admin.name":              "kv-admin",
}

type k8sObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Rules    []any `yaml:"rules"`
	Subjects []struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
	Spec struct {
		Replicas *int `yaml:"replicas"`
		Template struct {
			Spec struct {
				ServiceAccountName string `yaml:"serviceAccountName"`
				SecurityContext    struct {
					RunAsNonRoot *bool `yaml:"runAsNonRoot"`
				} `yaml:"securityContext"`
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
					SecurityContext struct {
						AllowPrivilegeEscalation *bool `yaml:"allowPrivilegeEscalation"`
					} `yaml:"securityContext"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func helmTemplate(sets map[string]string) (string, error) {
	args := []string{"template", "orchestrator", ".", "--namespace", "paas-system"}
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

func envMap(o k8sObject) map[string]string {
	env := map[string]string{}
	for _, e := range o.Spec.Template.Spec.Containers[0].Env {
		env[e.Name] = e.Value
	}
	return env
}

func TestRendersRequiredConfigAsEnvironment(t *testing.T) {
	// Arrange / Act
	env := envMap(find(t, render(t, baseSets()), "Deployment"))

	// Assert
	want := map[string]string{
		"PLATFORM_TRAEFIK_NAMESPACE":          "traefik",
		"PLATFORM_EGRESS_DENY_CIDRS":          "10.0.0.0/8,192.168.0.0/16",
		"PLATFORM_STORAGE_NAMESPACE":          "seaweedfs",
		"PLATFORM_STORAGE_POD_LABELS":         "app=seaweedfs-s3",
		"PLATFORM_STORAGE_PORT":               "8333",
		"PLATFORM_GATEWAY_PORT":               "443",
		"PLATFORM_GATEWAY_URL":                "https://api.example.com",
		"PLATFORM_POD_SECURITY_VERSION":       "v1.34",
		"PLATFORM_WORKLOAD_IDENTITY_AUDIENCE": "minerva-workload",
		"PLATFORM_APPS_BASE_DOMAIN":           "c1.apps.example.com",
		"PLATFORM_FLAGGER_ENABLED":            "false",
		"PLATFORM_KNATIVE_ENABLED":            "false",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
}

func TestRendersSecretReadersAsJSONTheOrchestratorParses(t *testing.T) {
	// Arrange / Act
	env := envMap(find(t, render(t, baseSets()), "Deployment"))

	// Assert
	var got map[string]struct{ Kind, Namespace, Name string }
	if err := json.Unmarshal([]byte(env["PLATFORM_ENV_SECRET_READERS"]), &got); err != nil {
		t.Fatalf("PLATFORM_ENV_SECRET_READERS = %q: %v", env["PLATFORM_ENV_SECRET_READERS"], err)
	}
	if got["config-admin"].Kind != "User" || got["config-admin"].Name != "platform:system:serviceaccount:config:config-admin" {
		t.Errorf("config-admin = %+v", got["config-admin"])
	}
	if got["build-controller"].Namespace != "build" || len(got) != 4 {
		t.Errorf("readers = %+v, want four entries", got)
	}
}

func TestRendersEgressPortLimitsOnlyWhenSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["config.egressPortLimits[0].cidr"] = "203.0.113.10/32"
	sets["config.egressPortLimits[0].ports"] = "{443,4222}"

	// Act
	unset := envMap(find(t, render(t, baseSets()), "Deployment"))
	set := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if v, ok := unset["PLATFORM_EGRESS_PORT_LIMITS"]; ok {
		t.Errorf("PLATFORM_EGRESS_PORT_LIMITS = %q, want unset", v)
	}
	if want := `[{"cidr":"203.0.113.10/32","ports":[443,4222]}]`; set["PLATFORM_EGRESS_PORT_LIMITS"] != want {
		t.Errorf("PLATFORM_EGRESS_PORT_LIMITS = %q, want %q", set["PLATFORM_EGRESS_PORT_LIMITS"], want)
	}
}

func TestRendersStorageCIDRsOnlyWhenSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["config.storageCIDRs"] = "{172.18.0.5/32,10.9.0.0/24}"

	// Act
	unset := envMap(find(t, render(t, baseSets()), "Deployment"))
	set := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if v, ok := unset["PLATFORM_STORAGE_CIDRS"]; ok {
		t.Errorf("PLATFORM_STORAGE_CIDRS = %q, want unset", v)
	}
	if want := "172.18.0.5/32,10.9.0.0/24"; set["PLATFORM_STORAGE_CIDRS"] != want {
		t.Errorf("PLATFORM_STORAGE_CIDRS = %q, want %q", set["PLATFORM_STORAGE_CIDRS"], want)
	}
}

func TestRendersStorageAddrsOnlyWhenSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["config.storageAddrs"] = "{172.18.0.5,203.0.113.10}"

	// Act
	unset := envMap(find(t, render(t, baseSets()), "Deployment"))
	set := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if v, ok := unset["PLATFORM_STORAGE_ADDRS"]; ok {
		t.Errorf("PLATFORM_STORAGE_ADDRS = %q, want unset", v)
	}
	if want := "172.18.0.5,203.0.113.10"; set["PLATFORM_STORAGE_ADDRS"] != want {
		t.Errorf("PLATFORM_STORAGE_ADDRS = %q, want %q", set["PLATFORM_STORAGE_ADDRS"], want)
	}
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
				t.Fatalf("rendered without %s; the Orchestrator refuses to start with no default, so the chart must fail first", key)
			}
			if !strings.Contains(out, "required") {
				t.Errorf("error does not explain the missing value: %s", out)
			}
		})
	}
}

func TestRunsAsSingleNonRootReplicaWithServiceAccount(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")
	spec := dep.Spec.Template.Spec

	// Assert
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 1 {
		t.Errorf("replicas = %v, want the default 1", dep.Spec.Replicas)
	}
	if spec.ServiceAccountName != "orchestrator" {
		t.Errorf("serviceAccountName = %q, want orchestrator", spec.ServiceAccountName)
	}
	if spec.SecurityContext.RunAsNonRoot == nil || !*spec.SecurityContext.RunAsNonRoot {
		t.Error("pod must set runAsNonRoot")
	}
	c := spec.Containers[0]
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("container must disable privilege escalation")
	}
	if c.Image != "registry.example/minerva/orchestrator:v0.0.1" {
		t.Errorf("image = %q", c.Image)
	}
}

func TestNotificationEnvAppearsOnlyWhenWorkerAddrIsSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["notification.workerAddr"] = "platform.example.com:443"
	sets["notification.hydraTokenURL"] = "https://platform.example.com/oauth2/token"
	sets["notification.hydraClientID"] = "orchestrator-c1"
	sets["notification.hydraClientSecretRef.name"] = "orchestrator-hydra"
	sets["notification.hydraClientSecretRef.key"] = "client-secret"

	// Act
	dep := find(t, render(t, sets), "Deployment")
	on := envMap(dep)

	// Assert
	if _, ok := off["ORCHESTRATOR_NOTIFICATION_WORKER_ADDR"]; ok {
		t.Error("notification env must be absent when workerAddr is unset")
	}
	if on["ORCHESTRATOR_NOTIFICATION_WORKER_ADDR"] != "platform.example.com:443" {
		t.Errorf("worker addr = %q", on["ORCHESTRATOR_NOTIFICATION_WORKER_ADDR"])
	}
	var secretRef string
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "ORCHESTRATOR_HYDRA_CLIENT_SECRET" && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
			secretRef = e.ValueFrom.SecretKeyRef.Name + "/" + e.ValueFrom.SecretKeyRef.Key
		}
	}
	if secretRef != "orchestrator-hydra/client-secret" {
		t.Errorf("client secret must come from a secretKeyRef, got %q", secretRef)
	}
}

func TestAuditEnvAppearsOnlyWhenWriterAddrIsSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.audit.svc:9096"
	sets["audit.sourceService"] = "orchestrator"
	sets["notification.hydraTokenURL"] = "https://platform.example.com/oauth2/token"
	sets["notification.hydraClientID"] = "orchestrator-c1"
	sets["notification.hydraClientSecretRef.name"] = "orchestrator-hydra"
	sets["notification.hydraClientSecretRef.key"] = "client-secret"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if _, ok := off["ORCHESTRATOR_AUDIT_WRITER_ADDR"]; ok {
		t.Error("audit env must be absent when writerAddr is unset")
	}
	if on["ORCHESTRATOR_AUDIT_WRITER_ADDR"] != "audit-writer.audit.svc:9096" || on["ORCHESTRATOR_AUDIT_SOURCE_SERVICE"] != "orchestrator" {
		t.Errorf("audit env = %q / %q", on["ORCHESTRATOR_AUDIT_WRITER_ADDR"], on["ORCHESTRATOR_AUDIT_SOURCE_SERVICE"])
	}
	if on["ORCHESTRATOR_HYDRA_CLIENT_ID"] != "orchestrator-c1" {
		t.Error("the Hydra client is rendered for audit even without notifications")
	}
	if _, ok := on["ORCHESTRATOR_NOTIFICATION_WORKER_ADDR"]; ok {
		t.Error("audit alone must not turn notifications on")
	}
}

func TestAuditRequiresHydraSettingsWhenWriterAddrIsSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["audit.writerAddr"] = "audit-writer.audit.svc:9096"

	// Act
	_, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Error("rendered with a writer address but no Hydra client; the Orchestrator would refuse to start")
	}
}

func TestFunctionInvokerImageAppearsOnlyWhenSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["config.functionInvokerImage"] = "ghcr.io/minerva/function-invoker:0.1.0"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if _, ok := off["PLATFORM_FUNCTION_INVOKER_IMAGE"]; ok {
		t.Error("PLATFORM_FUNCTION_INVOKER_IMAGE must be absent when functionInvokerImage is unset")
	}
	if on["PLATFORM_FUNCTION_INVOKER_IMAGE"] != "ghcr.io/minerva/function-invoker:0.1.0" {
		t.Errorf("invoker image = %q", on["PLATFORM_FUNCTION_INVOKER_IMAGE"])
	}
}

func TestPrometheusNamespaceAppearsOnlyWhenSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["config.prometheusNamespace"] = "monitoring"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if _, ok := off["PLATFORM_PROMETHEUS_NAMESPACE"]; ok {
		t.Error("PLATFORM_PROMETHEUS_NAMESPACE must be absent when prometheusNamespace is unset")
	}
	if on["PLATFORM_PROMETHEUS_NAMESPACE"] != "monitoring" {
		t.Errorf("prometheus namespace = %q", on["PLATFORM_PROMETHEUS_NAMESPACE"])
	}
}

func TestRegistryEgressEnvAppearsOnlyWhenConfigured(t *testing.T) {
	// Arrange: Build Pods push to the in-cluster registry through allow-egress-registry
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["config.registryNamespace"] = "registry"
	sets["config.registryPodLabels.app\\.kubernetes\\.io/name"] = "zot"
	sets["config.registryPort"] = "5000"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	for _, k := range []string{"PLATFORM_REGISTRY_NAMESPACE", "PLATFORM_REGISTRY_POD_LABELS", "PLATFORM_REGISTRY_PORT"} {
		if _, ok := off[k]; ok {
			t.Errorf("%s must be absent when the registry is not configured", k)
		}
	}
	want := map[string]string{
		"PLATFORM_REGISTRY_NAMESPACE":  "registry",
		"PLATFORM_REGISTRY_POD_LABELS": "app.kubernetes.io/name=zot",
		"PLATFORM_REGISTRY_PORT":       "5000",
	}
	for k, v := range want {
		if on[k] != v {
			t.Errorf("env %s = %q, want %q", k, on[k], v)
		}
	}
}

func TestRegistryEgressIsAllOrNothing(t *testing.T) {
	// Arrange: the Orchestrator refuses a partial set, so the chart must fail first
	sets := baseSets()
	sets["config.registryNamespace"] = "registry"

	// Act
	_, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Error("rendered with only registryNamespace; the Orchestrator would refuse to start")
	}
}

func TestNotificationRequiresHydraSettingsWhenWorkerAddrIsSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["notification.workerAddr"] = "platform.example.com:443"

	// Act
	_, err := helmTemplate(sets)

	// Assert
	if err == nil {
		t.Error("rendered with a worker address but no Hydra client; the Orchestrator would refuse to start")
	}
}

func TestDatabaseEnvAppearsOnlyWhenEnabled(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["database.enabled"] = "true"
	sets["database.imageRepository"] = "registry.example/postgres"
	sets["database.requireAntiAffinity"] = "true"
	sets["database.operatorNamespace"] = "cnpg-system"
	sets["database.backup.objectStore"] = "database-backups"
	sets["database.backup.bucket"] = "sys-database-backups"
	sets["database.backup.endpointURL"] = "http://seaweedfs-s3.seaweedfs:8333"
	sets["database.backup.credentialsSecret"] = "database-backup-s3"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	for name := range on {
		if strings.HasPrefix(name, "PLATFORM_DATABASE_") {
			if _, ok := off[name]; ok {
				t.Errorf("%s must be absent unless database.enabled is set", name)
			}
		}
	}
	for name, want := range map[string]string{
		"PLATFORM_DATABASE_ENABLED":                   "true",
		"PLATFORM_DATABASE_IMAGE_REPOSITORY":          "registry.example/postgres",
		"PLATFORM_DATABASE_REQUIRE_ANTI_AFFINITY":     "true",
		"PLATFORM_DATABASE_OPERATOR_NAMESPACE":        "cnpg-system",
		"PLATFORM_DATABASE_BACKUP_OBJECT_STORE":       "database-backups",
		"PLATFORM_DATABASE_BACKUP_BUCKET":             "sys-database-backups",
		"PLATFORM_DATABASE_BACKUP_ENDPOINT_URL":       "http://seaweedfs-s3.seaweedfs:8333",
		"PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET": "database-backup-s3",
	} {
		if on[name] != want {
			t.Errorf("%s = %q, want %q", name, on[name], want)
		}
	}
}

func TestDatabaseOptionalSettingsAreAbsentUnlessSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["database.enabled"] = "true"

	// Act
	env := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if env["PLATFORM_DATABASE_ENABLED"] != "true" {
		t.Fatalf("PLATFORM_DATABASE_ENABLED = %q", env["PLATFORM_DATABASE_ENABLED"])
	}
	for _, name := range []string{
		"PLATFORM_DATABASE_IMAGE_REPOSITORY", "PLATFORM_DATABASE_OPERATOR_NAMESPACE",
		"PLATFORM_DATABASE_BACKUP_OBJECT_STORE",
		"PLATFORM_DATABASE_BACKUP_BUCKET", "PLATFORM_DATABASE_BACKUP_ENDPOINT_URL",
		"PLATFORM_DATABASE_BACKUP_CREDENTIALS_SECRET",
	} {
		if _, ok := env[name]; ok {
			t.Errorf("%s must be absent so the process default applies", name)
		}
	}
	if env["PLATFORM_DATABASE_REQUIRE_ANTI_AFFINITY"] != "false" {
		t.Errorf("anti-affinity = %q, want false unless asked for", env["PLATFORM_DATABASE_REQUIRE_ANTI_AFFINITY"])
	}
}

func TestDatabaseBackupNeedsItsEndpointAndCredentialsSecret(t *testing.T) {
	for _, missing := range []string{"database.backup.endpointURL", "database.backup.credentialsSecret"} {
		t.Run(missing, func(t *testing.T) {
			// Arrange
			sets := baseSets()
			sets["database.enabled"] = "true"
			sets["database.backup.objectStore"] = "database-backups"
			sets["database.backup.endpointURL"] = "http://seaweedfs-s3.seaweedfs:8333"
			sets["database.backup.credentialsSecret"] = "database-backup-s3"
			delete(sets, missing)

			// Act
			out, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatalf("rendered a backup store without %s; the Orchestrator would refuse to start", missing)
			}
			if !strings.Contains(out, missing) {
				t.Errorf("error does not name the missing value: %s", out)
			}
		})
	}
}

func TestMoreThanOneReplicaTurnsLeaderElectionOn(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["replicas"] = "2"

	// Act
	dep := find(t, render(t, sets), "Deployment")

	// Assert
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 2 {
		t.Fatalf("replicas = %v, want 2", dep.Spec.Replicas)
	}
	got := map[string]string{}
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		got[e.Name] = e.Value
	}
	if got["LEADER_ELECT"] != "true" {
		t.Errorf("LEADER_ELECT = %q, want true with two replicas", got["LEADER_ELECT"])
	}
	if _, ok := got["POD_NAMESPACE"]; !ok {
		t.Error("POD_NAMESPACE (the Lease namespace) is not set")
	}
}

func TestSingleReplicaRunsWithoutLeaderElection(t *testing.T) {
	// Arrange / Act
	dep := find(t, render(t, baseSets()), "Deployment")

	// Assert
	for _, e := range dep.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "LEADER_ELECT" {
			t.Errorf("LEADER_ELECT is set for a single replica: %q", e.Value)
		}
	}
}

func TestReconcileConcurrencyReachesTheProcessOnlyWhenSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["reconcileConcurrency.all"] = "4"
	sets["reconcileConcurrency.application"] = "8"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if _, ok := off["RECONCILE_CONCURRENCY"]; ok {
		t.Error("RECONCILE_CONCURRENCY must be absent when reconcileConcurrency is unset")
	}
	if on["RECONCILE_CONCURRENCY"] != "4" {
		t.Errorf("RECONCILE_CONCURRENCY = %q, want 4", on["RECONCILE_CONCURRENCY"])
	}
	if on["RECONCILE_CONCURRENCY_APPLICATION"] != "8" {
		t.Errorf("RECONCILE_CONCURRENCY_APPLICATION = %q, want 8", on["RECONCILE_CONCURRENCY_APPLICATION"])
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
	caassert.Absent(t, without, "ORCHESTRATOR_PLATFORM_CA_FILE")
	caassert.Mounted(t, with, "ORCHESTRATOR_PLATFORM_CA_FILE", "installation-ca")
}

func TestRendersTenantNATSEnvOnlyWhenSet(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["config.tenantNATSCIDRs"] = "{172.18.0.6/32}"
	sets["config.tenantNATSAddrs"] = "{172.18.0.6,203.0.113.20}"

	// Act
	unset := envMap(find(t, render(t, baseSets()), "Deployment"))
	set := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	for _, name := range []string{"PLATFORM_TENANT_NATS_CIDRS", "PLATFORM_TENANT_NATS_ADDRS"} {
		if v, ok := unset[name]; ok {
			t.Errorf("%s = %q, want unset", name, v)
		}
	}
	if want := "172.18.0.6/32"; set["PLATFORM_TENANT_NATS_CIDRS"] != want {
		t.Errorf("PLATFORM_TENANT_NATS_CIDRS = %q, want %q", set["PLATFORM_TENANT_NATS_CIDRS"], want)
	}
	if want := "172.18.0.6,203.0.113.20"; set["PLATFORM_TENANT_NATS_ADDRS"] != want {
		t.Errorf("PLATFORM_TENANT_NATS_ADDRS = %q, want %q", set["PLATFORM_TENANT_NATS_ADDRS"], want)
	}
}

func TestKVEnvAppearsOnlyWhenEnabled(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["kv.enabled"] = "true"
	sets["kv.image"] = "valkey/valkey@sha256:0123"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	for name := range on {
		if strings.HasPrefix(name, "PLATFORM_KV_") {
			if _, ok := off[name]; ok {
				t.Errorf("%s must be absent unless kv.enabled is set", name)
			}
		}
	}
	for name, want := range map[string]string{
		"PLATFORM_KV_ENABLED": "true",
		"PLATFORM_KV_IMAGE":   "valkey/valkey@sha256:0123",
	} {
		if on[name] != want {
			t.Errorf("%s = %q, want %q", name, on[name], want)
		}
	}
}

func TestKVImageIsOptionalEvenWhenEnabled(t *testing.T) {
	// Arrange
	sets := baseSets()
	sets["kv.enabled"] = "true"

	// Act
	env := envMap(find(t, render(t, sets), "Deployment"))

	// Assert: empty keeps the process default (DefaultKVImage).
	if _, ok := env["PLATFORM_KV_IMAGE"]; ok {
		t.Error("PLATFORM_KV_IMAGE rendered with an empty kv.image")
	}
}

func TestVolumeRWXStorageClassIsAbsentUnlessSet(t *testing.T) {
	// Arrange
	off := envMap(find(t, render(t, baseSets()), "Deployment"))
	sets := baseSets()
	sets["config.volumeRWXStorageClass"] = "longhorn-rwx"

	// Act
	on := envMap(find(t, render(t, sets), "Deployment"))

	// Assert
	if _, ok := off["PLATFORM_VOLUME_RWX_STORAGE_CLASS"]; ok {
		t.Error("PLATFORM_VOLUME_RWX_STORAGE_CLASS must be absent so ReadWriteMany Volumes stay disabled")
	}
	if on["PLATFORM_VOLUME_RWX_STORAGE_CLASS"] != "longhorn-rwx" {
		t.Errorf("PLATFORM_VOLUME_RWX_STORAGE_CLASS = %q, want longhorn-rwx", on["PLATFORM_VOLUME_RWX_STORAGE_CLASS"])
	}
}
