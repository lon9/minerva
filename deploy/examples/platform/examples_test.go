// Package platformexample renders each Platform chart with its production values example
// and checks that the redundancy the example exists for actually reaches the manifests.
package platformexample

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type object struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec map[string]any `yaml:"spec"`
}

func render(t *testing.T, chart, example string, sets ...string) []object {
	t.Helper()
	args := []string{"template", "r", "-n", "traefik", "../../helm/" + chart, "-f", example}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	var out, errb bytes.Buffer
	cmd := exec.Command("helm", args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm %v: %v\n%s", args, err, errb.String())
	}
	var objs []object
	dec := yaml.NewDecoder(&out)
	for {
		var o object
		if err := dec.Decode(&o); err != nil {
			break
		}
		if o.Kind != "" {
			objs = append(objs, o)
		}
	}
	return objs
}

func find(objs []object, kind, namePart string) *object {
	for i := range objs {
		if objs[i].Kind == kind && strings.Contains(objs[i].Metadata.Name, namePart) {
			return &objs[i]
		}
	}
	return nil
}

func TestPostgresExampleEnablesTheBackup(t *testing.T) {
	objs := render(t, "postgres", "postgres.yaml")

	if find(objs, "ScheduledBackup", "") == nil {
		t.Error("no ScheduledBackup: the example must turn the backup on")
	}
	if find(objs, "ObjectStore", "") == nil {
		t.Error("no ObjectStore for the Barman Cloud plugin")
	}
	if find(objs, "Pooler", "") == nil {
		t.Error("no Pooler")
	}
	c := find(objs, "Cluster", "")
	if c == nil || c.Spec["instances"] != 3 {
		t.Errorf("Cluster instances = %v, want 3", c)
	}
}

func TestPostgresExampleBoundsStatementAndIdleTransactionTime(t *testing.T) {
	objs := render(t, "postgres", "postgres.yaml")

	c := find(objs, "Cluster", "")
	if c == nil {
		t.Fatal("no Cluster")
	}
	pg, _ := c.Spec["postgresql"].(map[string]any)
	params, _ := pg["parameters"].(map[string]any)
	if v, ok := params["idle_in_transaction_session_timeout"]; !ok || v == "" || v == "0" {
		t.Errorf("idle_in_transaction_session_timeout = %v, want a bounded timeout", v)
	}
	if v, ok := params["statement_timeout"]; ok {
		t.Errorf("statement_timeout = %v on the whole cluster also cancels base backups", v)
	}
	raw, err := os.ReadFile("postgres.yaml")
	if err != nil || !strings.Contains(string(raw), "\nstatementTimeout: 60s\n") {
		t.Errorf("no statementTimeout for the services' databases (%v)", err)
	}
}

func TestSeaweedfsExampleReplicatesAndExternalisesTheFilerMetadata(t *testing.T) {
	objs := render(t, "seaweedfs", "seaweedfs.yaml")

	for name, want := range map[string]int{"master": 3, "volume": 3, "filer": 2} {
		o := find(objs, "StatefulSet", name)
		if o == nil || o.Spec["replicas"] != want {
			t.Errorf("%s replicas: got %v, want %d", name, o, want)
		}
	}
	if find(objs, "Deployment", "s3") == nil {
		t.Error("no standalone S3 gateway Deployment")
	}
}

func TestTraefikExampleRunsThreeReplicasWithABudget(t *testing.T) {
	objs := render(t, "traefik", "traefik.yaml", "webTLS.terminatedUpstream=true")

	d := find(objs, "Deployment", "")
	if d == nil || d.Spec["replicas"] != 3 {
		t.Errorf("Traefik Deployment replicas: got %v, want 3", d)
	}
	if find(objs, "PodDisruptionBudget", "") == nil {
		t.Error("no PodDisruptionBudget")
	}
}

// Values each chart refuses to render without; the example deliberately leaves them to the operator.
var controllerRequired = map[string][]string{
	"routing-controller": {"image.repository=r.example/rc", "image.tag=t"},
	"storage-controller": {
		"image.repository=r.example/sc", "image.tag=t", "networkPolicy.traefikNamespace=traefik",
		"s3.endpoint=http://s3:8333", "s3.accessKeyRef.name=n", "s3.accessKeyRef.key=k",
		"s3.secretKeyRef.name=n", "s3.secretKeyRef.key=k",
	},
}

func TestControllersExampleRunsAStandbyAndABudget(t *testing.T) {
	for c, sets := range controllerRequired {
		t.Run(c, func(t *testing.T) {
			objs := render(t, c, "controllers.yaml", sets...)

			d := find(objs, "Deployment", "")
			if d == nil || d.Spec["replicas"] != 2 {
				t.Errorf("replicas: got %v, want 2", d)
			}
			if find(objs, "PodDisruptionBudget", "") == nil {
				t.Error("no PodDisruptionBudget")
			}
		})
	}
}

func TestBackupReplicatorExampleCopiesToAnOffClusterBucket(t *testing.T) {
	objs := render(t, "backup-replicator", "backup-replicator.yaml")

	cj := find(objs, "CronJob", "backup-replicator")
	if cj == nil {
		t.Fatal("the example must render the replication CronJob")
	}
	if cj.Spec["concurrencyPolicy"] != "Forbid" {
		t.Errorf("concurrencyPolicy = %v, want Forbid", cj.Spec["concurrencyPolicy"])
	}
}

func TestBackupReplicatorExampleFindsTheAuditArchiveBuckets(t *testing.T) {
	cmd := exec.Command("helm", "template", "r", "-n", "paas-storage", "../../helm/backup-replicator", "-f", "backup-replicator.yaml")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "AuditPlatformAdminService/ListArchiveBuckets") {
		t.Error("the example must turn auditArchives on")
	}
}

func TestEtcdSnapshotExampleSchedulesHourlyUploadsOffCluster(t *testing.T) {
	objs := render(t, "etcd-snapshot", "etcd-snapshot.yaml")

	cj := find(objs, "CronJob", "etcd-snapshot")
	if cj == nil {
		t.Fatal("the example must render the snapshot CronJob")
	}
	if cj.Spec["schedule"] != "0 * * * *" {
		t.Errorf("schedule = %v, want hourly (ADR-0137 RPO 1h)", cj.Spec["schedule"])
	}
	if cj.Spec["concurrencyPolicy"] != "Forbid" {
		t.Errorf("concurrencyPolicy = %v, want Forbid", cj.Spec["concurrencyPolicy"])
	}
}

// The production cluster is k3s: with kubeadm's label value no node matches, and with its
// certificate names etcdctl cannot connect, so no snapshot is ever taken.
func TestEtcdSnapshotExampleFitsK3s(t *testing.T) {
	cj := find(render(t, "etcd-snapshot", "etcd-snapshot.yaml"), "CronJob", "etcd-snapshot")
	if cj == nil {
		t.Fatal("no snapshot CronJob")
	}
	pod, _ := dig(cj.Spec, "jobTemplate", "spec", "template", "spec").(map[string]any)
	if got := dig(pod, "nodeSelector", "node-role.kubernetes.io/control-plane"); got != "true" {
		t.Errorf("control-plane label = %q, want k3s's \"true\"", got)
	}
	if s := fmt.Sprint(pod); !strings.Contains(s, "path:/var/lib/rancher/k3s/server/tls/etcd ") || !strings.Contains(s, "--cert=/pki/client.crt") {
		t.Errorf("does not read k3s's etcd certificates: %s", s)
	}
}

// The filer metadata is the only index of every object, so its Postgres is backed up like the
// Platform's own (ADR-0137), and the two example files must agree on how the filer reaches it.
func TestSeaweedfsMetaExampleBacksUpTheFilerMetadataOffCluster(t *testing.T) {
	objs := render(t, "postgres", "seaweedfs-meta.yaml")

	if find(objs, "ScheduledBackup", "seaweedfs-meta") == nil {
		t.Error("no ScheduledBackup for the filer metadata")
	}
	store := find(objs, "ObjectStore", "seaweedfs-meta")
	if store == nil {
		t.Fatal("no ObjectStore for the filer metadata")
	}
	endpoint := dig(store.Spec, "configuration", "endpointURL")
	if s := fmt.Sprint(endpoint); !strings.HasPrefix(s, "https://") || strings.Contains(s, ".svc") {
		t.Errorf("backup endpoint = %v, want one outside the cluster: SeaweedFS cannot hold its own metadata backup", endpoint)
	}
	c := find(objs, "Cluster", "seaweedfs-meta")
	if c == nil || c.Spec["instances"] != 3 {
		t.Fatalf("Cluster = %v, want 3 instances", c)
	}
	if c.Spec["plugins"] == nil {
		t.Error("the Cluster does not archive its WAL")
	}
	if find(objs, "Pooler", "") != nil {
		t.Error("the filer connects to the primary directly: render no Pooler")
	}
}

func TestSeaweedfsExampleMatchesItsMetadataPostgres(t *testing.T) {
	pg := render(t, "postgres", "seaweedfs-meta.yaml")
	filer := dig(readValues(t, "seaweedfs.yaml"), "filer").(map[string]any)
	store := dig(filer, "metadataStore", "postgres").(map[string]any)
	defaults := dig(readValues(t, "../../helm/seaweedfs/values.yaml"), "filer", "metadataStore", "postgres").(map[string]any)

	c := find(pg, "Cluster", "seaweedfs-meta")
	if c == nil {
		t.Fatal("no seaweedfs-meta Cluster")
	}
	if want := c.Metadata.Name + "-rw.paas-storage.svc"; store["host"] != want {
		t.Errorf("filer host = %v, want %s", store["host"], want)
	}
	roles, _ := dig(c.Spec, "managed", "roles").([]any)
	if len(roles) != 1 {
		t.Fatalf("managed roles = %v, want only the filer's", roles)
	}
	role := roles[0].(map[string]any)
	if role["name"] != defaults["username"] {
		t.Errorf("role = %v, filer username = %v", role["name"], defaults["username"])
	}
	if got := dig(role, "passwordSecret", "name"); got != store["passwordSecretName"] {
		t.Errorf("role password Secret = %v, filer reads %v", got, store["passwordSecretName"])
	}
	db := find(pg, "Database", "seaweedfs-meta")
	if db == nil || db.Spec["name"] != defaults["database"] {
		t.Errorf("Database = %v, filer database = %v", db, defaults["database"])
	}

	perFiler := defaults["maxConnections"]
	if v, ok := store["maxConnections"]; ok {
		perFiler = v
	}
	limit, err := strconv.Atoi(fmt.Sprint(dig(c.Spec, "postgresql", "parameters", "max_connections")))
	if err != nil {
		t.Fatalf("max_connections: %v", err)
	}
	// CloudNativePG keeps some connections for replication, the exporter and itself.
	const reserved = 20
	if used := filer["replicas"].(int) * perFiler.(int); used+reserved > limit {
		t.Errorf("filers may open %d connections, max_connections = %d: the last filer would crash-loop", used, limit)
	}

	policy := find(pg, "NetworkPolicy", "seaweedfs-meta")
	if policy == nil {
		t.Fatal("no NetworkPolicy")
	}
	raw, err := yaml.Marshal(policy.Spec["ingress"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "app.kubernetes.io/name: seaweedfs-filer") {
		t.Error("the NetworkPolicy does not admit the filer on 5432")
	}
}

func readValues(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

// dig returns the value at keys, or nil when any step is missing.
func dig(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		next, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = next[k]
	}
	return cur
}

// The stores that replicate their own data must not keep two copies on one node.
func TestReplicatedStoresExampleForbidsSharingANode(t *testing.T) {
	stores := map[string][]string{
		"seaweedfs":   {"seaweedfs.yaml"},
		"nats":        {"../../dev/cluster/stack-values/nats.yaml", "replicated-stores.yaml"},
		"nats-tenant": {"../../dev/cluster/stack-values/nats-tenant.yaml", "replicated-stores.yaml"},
		"clickhouse":  {"../../dev/cluster/stack-values/clickhouse.yaml", "replicated-stores.yaml"},
	}
	for chart, files := range stores {
		t.Run(chart, func(t *testing.T) {
			var sets []string
			for _, f := range files[1:] {
				for k, v := range readValues(t, f) {
					sets = append(sets, fmt.Sprintf("%s=%v", k, v))
				}
			}
			found := 0
			for _, o := range render(t, chart, files[0], sets...) {
				if o.Kind != "StatefulSet" {
					continue
				}
				found++
				if dig(o.Spec, "template", "spec", "affinity", "podAntiAffinity", "requiredDuringSchedulingIgnoredDuringExecution") == nil {
					t.Errorf("%s may put two replicas on one node", o.Metadata.Name)
				}
			}
			if found == 0 {
				t.Error("no StatefulSet rendered")
			}
		})
	}
}

func TestPostgresExamplesForbidSharingANode(t *testing.T) {
	for _, example := range []string{"postgres.yaml", "seaweedfs-meta.yaml"} {
		t.Run(example, func(t *testing.T) {
			c := find(render(t, "postgres", example), "Cluster", "")
			if c == nil {
				t.Fatal("no Cluster")
			}
			if got := dig(c.Spec, "affinity", "podAntiAffinityType"); got != "required" {
				t.Errorf("podAntiAffinityType = %v, want required", got)
			}
		})
	}
}

// The alerts of the first release: the direct webhook, the bridge into the notification service,
// the backup of both platform Postgres Clusters, and a missing backup job (OPS-04).
func TestPrometheusExampleWatchesTheBackupsAndDeliversAlerts(t *testing.T) {
	cmd := exec.Command("helm", "template", "prometheus", "../../helm/prometheus", "-n", "monitoring", "-f", "prometheus.yaml")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{
		`names: ["postgres","paas-storage"]`,
		"alert: EtcdSnapshotMissing",
		"alert: BackupReplicationMissing",
		"alert: PlatformPostgresBackupStale",
		"discord_configs",
		"alertmanager-bridge.monitoring.svc.cluster.local:8095/alerts",
		"secretName: alertmanager-heartbeat", // the monitor outside the cluster (R-11)
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("rendered manifests lack %q", want)
		}
	}
	if strings.Contains(string(out), "insecure_skip_verify: true") {
		t.Error("the example skips TLS verification")
	}
}
