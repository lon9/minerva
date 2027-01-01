package orchestrator

import (
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"time"

	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// DefaultDatabaseImageRepository is CNPG's own PostgreSQL image. Pinning the
	// tag to the major version matters: a Cluster with no imageName follows the
	// newest major (spike D8).
	DefaultDatabaseImageRepository = "ghcr.io/cloudnative-pg/postgresql"
	// databaseImageFlavor completes the tag, <major>-standard-trixie. standard has the
	// extensions the Database Service allows (minimal lacks pgvector), and the Debian
	// release is named so that it never changes under a database.
	databaseImageFlavor = "standard-trixie"
	// DefaultDatabaseOperatorNamespace is where the CNPG chart installs by default.
	DefaultDatabaseOperatorNamespace = "cnpg-system"
	// DefaultDatabaseBackupBucket is the system bucket (ADR-0092, purpose "backups") that
	// holds every Database's backups and WAL (ADR-0118).
	DefaultDatabaseBackupBucket = "sys-database-backups"
	// databaseBackupRetention is the PITR window, the same for every Database (ADR-0118).
	databaseBackupRetention = "7d"

	databaseOwnerRole = paasv1beta1.DatabaseOwnerName

	annotationCNPGHibernation = "cnpg.io/hibernation"
	// annotationClusterAutoscalerSafeToEvict set to "false" keeps the Cluster Autoscaler from
	// scaling in a node that hosts an instance: the data lives on the node's volume and a
	// single instance has no replica to fail over to. Operators drain such nodes by hand.
	annotationClusterAutoscalerSafeToEvict = "cluster-autoscaler.kubernetes.io/safe-to-evict"
	labelCNPGCluster                       = "cnpg.io/cluster"
	barmanPluginName                       = "barman-cloud.cloudnative-pg.io"
	restoreSourceName                      = "origin"
	// cnpgInstanceManagerPort is the status endpoint the operator polls.
	cnpgInstanceManagerPort = 8000
	// cnpgMetricsPort is the exporter Prometheus scrapes (GetUsage reads its series).
	cnpgMetricsPort = 9187
	postgresPort    = 5432
	// requireTLSRule goes in front of CNPG's own pg_hba rules, which otherwise
	// end in a plaintext "host all all all scram-sha-256" (spike D6).
	requireTLSRule = "hostnossl all all all reject"
)

var (
	// DatabaseClusterGVK identifies CloudNativePG's Cluster. It is handled
	// unstructured so the Orchestrator does not import CNPG's Go module for
	// one CRD, like the Flagger Canary and Knative Configuration.
	DatabaseClusterGVK = schema.GroupVersionKind{Group: "postgresql.cnpg.io", Version: "v1", Kind: "Cluster"}
	// DatabaseScheduledBackupGVK identifies CloudNativePG's ScheduledBackup.
	DatabaseScheduledBackupGVK = schema.GroupVersionKind{Group: "postgresql.cnpg.io", Version: "v1", Kind: "ScheduledBackup"}
	// DatabaseObjectStoreGVK identifies the Barman Cloud Plugin's ObjectStore.
	DatabaseObjectStoreGVK = schema.GroupVersionKind{Group: "barmancloud.cnpg.io", Version: "v1", Kind: "ObjectStore"}

	// DatabaseContentsGVK identifies CloudNativePG's Database: a logical database inside a
	// Cluster, not to be confused with ours.
	DatabaseContentsGVK = schema.GroupVersionKind{Group: "postgresql.cnpg.io", Version: "v1", Kind: "Database"}

	errBackupNotConfigured = errors.New("backups are not configured, so a Database cannot be restored")
)

// databasePlanSpec is one fixed plan (database-service-design.md ch.4). The
// numbers are provisional until Phase 6 measures a production-like node; the
// memory/shared_buffers ratio and nano's footprint come from spike D2.
type databasePlanSpec struct {
	cpuRequest, cpuLimit string
	// memoryMiB is both request and limit: a database that is evicted or
	// OOM-killed loses its page cache, so memory is never overcommitted.
	memoryMiB int
	// sharedBuffersMiB is a quarter of memoryMiB; CNPG's default of 128MB would
	// take half of nano's limit.
	sharedBuffersMiB int
	maxConnections   int
	workMemMiB       int
	maintenanceMiB   int
}

var databasePlans = map[paasv1beta1.DatabasePlan]databasePlanSpec{
	paasv1beta1.DatabasePlanNano:   {"100m", "500m", 256, 64, 20, 2, 32},
	paasv1beta1.DatabasePlanSmall:  {"500m", "1", 1024, 256, 100, 4, 64},
	paasv1beta1.DatabasePlanMedium: {"1", "2", 4096, 1024, 200, 8, 256},
}

// databaseLabels is carried by the Cluster and, through inheritedMetadata, by
// its Pods, so observability and quotas can attribute them to the Database.
func databaseLabels(db *paasv1beta1.Database) map[string]string {
	return map[string]string{
		paasv1beta1.LabelProjectID:     db.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID: db.Labels[paasv1beta1.LabelEnvironmentID],
		paasv1beta1.LabelDatabaseID:    db.Name,
		paasv1beta1.LabelWorkloadKind:  paasv1beta1.WorkloadKindDatabase,
		paasv1beta1.LabelWorkloadID:    db.Name,
	}
}

func (c Config) databaseImageRepository() string {
	if c.DatabaseImageRepository != "" {
		return c.DatabaseImageRepository
	}
	return DefaultDatabaseImageRepository
}

func (c Config) databaseOperatorNamespace() string {
	if c.DatabaseOperatorNamespace != "" {
		return c.DatabaseOperatorNamespace
	}
	return DefaultDatabaseOperatorNamespace
}

func databaseInstances(db *paasv1beta1.Database) int64 {
	if db.Spec.HighAvailability {
		return 3
	}
	return 1
}

func databasePostgresql(db *paasv1beta1.Database, plan databasePlanSpec) map[string]any {
	config := map[string]any{
		"parameters": plan.parameters(),
		"pg_hba":     []any{requireTLSRule},
	}
	if db.Spec.HighAvailability {
		// One of the two replicas confirms every commit. preferred: writes go on when
		// neither is reachable.
		config["synchronous"] = map[string]any{"method": "any", "number": int64(1), "dataDurability": "preferred"}
	}
	return config
}

// buildCluster translates a Database into the CNPG Cluster that realises it. It
// is pure: owner references and the desired-state hash are added by the caller.
func buildCluster(db *paasv1beta1.Database, cfg Config) (*unstructured.Unstructured, error) {
	if db.Spec.Engine != "" && db.Spec.Engine != paasv1beta1.DatabaseEnginePostgres {
		return nil, fmt.Errorf("database engine %q is not supported", db.Spec.Engine)
	}
	plan, ok := databasePlans[db.Spec.Plan]
	if !ok {
		return nil, fmt.Errorf("database plan %q is not supported", db.Spec.Plan)
	}
	bootstrap, external, err := databaseBootstrap(db, cfg)
	if err != nil {
		return nil, err
	}
	labels := databaseLabels(db)
	spec := map[string]any{
		"instances":             databaseInstances(db),
		"imageName":             cfg.databaseImageRepository() + ":" + db.Spec.Version + "-" + databaseImageFlavor,
		"enableSuperuserAccess": false,
		"storage":               map[string]any{"size": strconv.Itoa(int(db.Spec.StorageGB)) + "Gi"},
		"resources": map[string]any{
			"requests": map[string]any{"cpu": plan.cpuRequest, "memory": plan.memory()},
			"limits":   map[string]any{"cpu": plan.cpuLimit, "memory": plan.memory()},
		},
		"postgresql": databasePostgresql(db, plan),
		"inheritedMetadata": map[string]any{
			"labels":      stringMapToAny(labels),
			"annotations": map[string]any{annotationClusterAutoscalerSafeToEvict: "false"},
		},
		"bootstrap": bootstrap,
		// Without a managed role CNPG sets the owner's password once, at initdb, and
		// ignores later edits of <name>-app; RotateDatabaseCredentials relies on this.
		"managed": map[string]any{"roles": []any{map[string]any{
			"name":           databaseOwnerRole,
			"ensure":         "present",
			"login":          true,
			"passwordSecret": map[string]any{"name": paasv1beta1.DatabaseAppSecretName(db.Name)},
		}}},
	}
	if external != nil {
		spec["externalClusters"] = external
	}
	if db.Spec.HighAvailability {
		spec["affinity"] = map[string]any{
			"enablePodAntiAffinity": true,
			"topologyKey":           "kubernetes.io/hostname",
			"podAntiAffinityType":   antiAffinityType(cfg),
		}
	}
	if cfg.DatabaseBackupObjectStore != "" {
		spec["plugins"] = []any{map[string]any{
			"name":          barmanPluginName,
			"isWALArchiver": true,
			"parameters":    map[string]any{"barmanObjectName": cfg.DatabaseBackupObjectStore},
		}}
	}
	cluster := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	cluster.SetGroupVersionKind(DatabaseClusterGVK)
	cluster.SetName(db.Name)
	cluster.SetNamespace(db.Namespace)
	cluster.SetLabels(labels)
	cluster.SetAnnotations(map[string]string{annotationCNPGHibernation: hibernationValue(db.Spec.Suspended)})
	return cluster, nil
}

// memory is the canonical quantity ("256Mi", "1Gi"), which is what the API
// server hands back, so the desired-state hash stays comparable.
func (p databasePlanSpec) memory() string {
	return resource.NewQuantity(int64(p.memoryMiB)<<20, resource.BinarySI).String()
}

func (p databasePlanSpec) parameters() map[string]any {
	return map[string]any{
		"max_connections":      strconv.Itoa(p.maxConnections),
		"shared_buffers":       strconv.Itoa(p.sharedBuffersMiB) + "MB",
		"effective_cache_size": strconv.Itoa(p.memoryMiB/2) + "MB",
		"work_mem":             strconv.Itoa(p.workMemMiB) + "MB",
		"maintenance_work_mem": strconv.Itoa(p.maintenanceMiB) + "MB",
		"max_wal_size":         "512MB",
		"min_wal_size":         "80MB",
	}
}

func antiAffinityType(cfg Config) string {
	if cfg.DatabaseRequireAntiAffinity {
		return "required"
	}
	return "preferred"
}

func hibernationValue(suspended bool) string {
	if suspended {
		return "on"
	}
	return "off"
}

// databaseBootstrap is initdb for a new Database, or recovery from the source
// Database's backups for a restore (ADR-0118: always a new Database).
func databaseBootstrap(db *paasv1beta1.Database, cfg Config) (map[string]any, []any, error) {
	restore := db.Spec.RestoreFrom
	if restore == nil {
		return map[string]any{"initdb": map[string]any{"database": databaseOwnerRole, "owner": databaseOwnerRole}}, nil, nil
	}
	if cfg.DatabaseBackupObjectStore == "" {
		return nil, nil, errBackupNotConfigured
	}
	recovery := map[string]any{"source": restoreSourceName}
	if restore.TargetTime != nil {
		recovery["recoveryTarget"] = map[string]any{"targetTime": restore.TargetTime.UTC().Format(time.RFC3339)}
	}
	external := []any{map[string]any{
		"name": restoreSourceName,
		"plugin": map[string]any{
			"name":       barmanPluginName,
			"parameters": map[string]any{"barmanObjectName": cfg.DatabaseBackupObjectStore, "serverName": restore.DatabaseID},
		},
	}}
	return map[string]any{"recovery": recovery}, external, nil
}

func (c Config) databaseBackupBucket() string {
	if c.DatabaseBackupBucket != "" {
		return c.DatabaseBackupBucket
	}
	return DefaultDatabaseBackupBucket
}

// buildObjectStore is the Barman ObjectStore a Namespace's Databases archive to. Its path stops
// at the Project: each Cluster's serverName (the Database id) adds the second segment, giving
// <project_id>/<database_id>/ (ADR-0118). The Databases of one Namespace belong to one Project,
// so they all want the same store, and a restore reads another Database's backups through it.
func buildObjectStore(db *paasv1beta1.Database, cfg Config) *unstructured.Unstructured {
	secretKey := func(key string) map[string]any {
		return map[string]any{"name": cfg.DatabaseBackupCredentialsSecret, "key": key}
	}
	store := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"retentionPolicy": databaseBackupRetention,
		"configuration": map[string]any{
			"destinationPath": "s3://" + cfg.databaseBackupBucket() + "/" + db.Labels[paasv1beta1.LabelProjectID],
			"endpointURL":     cfg.DatabaseBackupEndpointURL,
			"s3Credentials": map[string]any{
				"accessKeyId":     secretKey("ACCESS_KEY_ID"),
				"secretAccessKey": secretKey("ACCESS_SECRET_KEY"),
				// The Storage Service hands out STS credentials (ADR-0092); the key pair alone is refused.
				"sessionToken": secretKey("ACCESS_SESSION_TOKEN"),
			},
			"wal":  map[string]any{"compression": "gzip"},
			"data": map[string]any{"compression": "gzip"},
		},
	}}}
	store.SetGroupVersionKind(DatabaseObjectStoreGVK)
	store.SetName(cfg.DatabaseBackupObjectStore)
	store.SetNamespace(db.Namespace)
	// The credentials reconciler confines its STS set to this Project's prefix (IMP-11).
	store.SetLabels(map[string]string{paasv1beta1.LabelProjectID: db.Labels[paasv1beta1.LabelProjectID]})
	return store
}

// buildScheduledBackup is the daily base backup. Its time of day comes from a
// hash of the Database name so that the fleet does not back up at one instant.
func buildScheduledBackup(db *paasv1beta1.Database) *unstructured.Unstructured {
	h := fnv.New32a()
	_, _ = h.Write([]byte(db.Name))
	minuteOfDay := h.Sum32() % (24 * 60)
	b := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		// CNPG's cron has a leading seconds field.
		"schedule":             fmt.Sprintf("0 %d %d * * *", minuteOfDay%60, minuteOfDay/60),
		"method":               "plugin",
		"pluginConfiguration":  map[string]any{"name": barmanPluginName},
		"cluster":              map[string]any{"name": db.Name},
		"immediate":            true,
		"backupOwnerReference": "self",
		// A hibernated cluster has nothing to back up; the schedule would only fail.
		"suspend": db.Spec.Suspended,
	}}}
	b.SetGroupVersionKind(DatabaseScheduledBackupGVK)
	b.SetName(db.Name)
	b.SetNamespace(db.Namespace)
	b.SetLabels(databaseLabels(db))
	return b
}

// buildDatabaseNetworkPolicy opens what the Environment default-deny closes for
// the CNPG machinery. Tenant workloads need no rule here: allow-same-namespace
// already admits them on 5432, and other Namespaces stay denied. The instance
// manager's egress to the kube-apiserver is not here: a standard ipBlock cannot
// select it on Cilium, so deploy/cluster/cilium opens it by entity.
func buildDatabaseNetworkPolicy(db *paasv1beta1.Database, cfg Config) *networkingv1.NetworkPolicy {
	policy := newPolicy(db.Namespace, db.Name+"-cnpg", networkingv1.PolicyTypeIngress)
	policy.Labels = databaseLabels(db)
	policy.Spec.PodSelector = metav1.LabelSelector{MatchLabels: map[string]string{labelCNPGCluster: db.Name}}
	policy.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{
		From:  []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector(cfg.databaseOperatorNamespace())}},
		Ports: []networkingv1.NetworkPolicyPort{tcpPort(cnpgInstanceManagerPort)},
	}}
	if cfg.PrometheusNamespace != "" {
		policy.Spec.Ingress = append(policy.Spec.Ingress, networkingv1.NetworkPolicyIngressRule{
			From:  []networkingv1.NetworkPolicyPeer{{NamespaceSelector: namespaceSelector(cfg.PrometheusNamespace)}},
			Ports: []networkingv1.NetworkPolicyPort{tcpPort(cnpgMetricsPort)},
		})
	}
	return policy
}
