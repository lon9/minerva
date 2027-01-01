package orchestrator

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	dbName      = "db-aaaaaaaaaa"
	dbNamespace = "env-e1"
)

func testDatabase(mutate func(*paasv1beta1.Database)) *paasv1beta1.Database {
	db := &paasv1beta1.Database{
		Name: dbName, Namespace: dbNamespace, UID: "uid-db", Generation: 1,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     "p1",
			paasv1beta1.LabelEnvironmentID: "e1",
			paasv1beta1.LabelDatabaseID:    dbName,
		},
		Spec: paasv1beta1.DatabaseSpec{
			Name: "orders-db", DisplayName: "orders-db", Engine: paasv1beta1.DatabaseEnginePostgres, Version: "17",
			Plan: paasv1beta1.DatabasePlanSmall, StorageGB: 20, DeletionProtection: true,
		},
	}
	if mutate != nil {
		mutate(db)
	}
	return db
}

func nested[T any](t *testing.T, o *unstructured.Unstructured, get func(map[string]any, ...string) (T, bool, error), path ...string) T {
	t.Helper()
	v, found, err := get(o.Object, path...)
	require.NoError(t, err, path)
	require.True(t, found, "missing %v", path)
	return v
}

func TestBuildCluster_translatesTheSpecIntoAHardenedSingleInstanceCluster(t *testing.T) {
	// Arrange
	db := testDatabase(nil)

	// Act
	c, err := buildCluster(db, Config{})

	// Assert
	require.NoError(t, err)
	require.Equal(t, DatabaseClusterGVK, c.GroupVersionKind())
	require.Equal(t, dbName, c.GetName())
	require.Equal(t, dbNamespace, c.GetNamespace())
	require.Equal(t, int64(1), nested(t, c, unstructured.NestedInt64, "spec", "instances"))
	require.Equal(t, "ghcr.io/cloudnative-pg/postgresql:17-standard-trixie", nested(t, c, unstructured.NestedString, "spec", "imageName"))
	require.False(t, nested(t, c, unstructured.NestedBool, "spec", "enableSuperuserAccess"))
	require.Equal(t, "20Gi", nested(t, c, unstructured.NestedString, "spec", "storage", "size"))
	require.Equal(t, []string{"hostnossl all all all reject"}, nested(t, c, unstructured.NestedStringSlice, "spec", "postgresql", "pg_hba"))
	_, hasSync, _ := unstructured.NestedFieldNoCopy(c.Object, "spec", "postgresql", "synchronous")
	require.False(t, hasSync, "a single instance has no synchronous replica")
}

func TestBuildCluster_labelsTheClusterAndItsPodsForObservabilityAndPolicies(t *testing.T) {
	// Act
	c, err := buildCluster(testDatabase(nil), Config{})

	// Assert
	require.NoError(t, err)
	want := map[string]string{
		paasv1beta1.LabelProjectID:     "p1",
		paasv1beta1.LabelEnvironmentID: "e1",
		paasv1beta1.LabelDatabaseID:    dbName,
		paasv1beta1.LabelWorkloadKind:  paasv1beta1.WorkloadKindDatabase,
		paasv1beta1.LabelWorkloadID:    dbName,
	}
	require.Equal(t, want, c.GetLabels())
	inherited := nested(t, c, unstructured.NestedStringMap, "spec", "inheritedMetadata", "labels")
	require.Equal(t, want, inherited)
}

func TestBuildCluster_keepsTheClusterAutoscalerFromEvictingTheInstances(t *testing.T) {
	for _, ha := range []bool{false, true} {
		// Arrange
		db := testDatabase(func(d *paasv1beta1.Database) { d.Spec.HighAvailability = ha })

		// Act
		c, err := buildCluster(db, Config{})

		// Assert
		require.NoError(t, err)
		got := nested(t, c, unstructured.NestedStringMap, "spec", "inheritedMetadata", "annotations")
		require.Equal(t, map[string]string{annotationClusterAutoscalerSafeToEvict: "false"}, got, "ha=%v", ha)
	}
}

func TestBuildCluster_derivesResourcesAndParametersFromThePlan(t *testing.T) {
	cases := map[paasv1beta1.DatabasePlan]struct {
		cpuRequest, cpuLimit, memory, maxConnections, sharedBuffers string
	}{
		paasv1beta1.DatabasePlanNano:   {"100m", "500m", "256Mi", "20", "64MB"},
		paasv1beta1.DatabasePlanSmall:  {"500m", "1", "1Gi", "100", "256MB"},
		paasv1beta1.DatabasePlanMedium: {"1", "2", "4Gi", "200", "1024MB"},
	}
	for plan, want := range cases {
		t.Run(string(plan), func(t *testing.T) {
			// Arrange
			db := testDatabase(func(d *paasv1beta1.Database) { d.Spec.Plan, d.Spec.StorageGB = plan, 5 })

			// Act
			c, err := buildCluster(db, Config{})

			// Assert
			require.NoError(t, err)
			require.Equal(t, want.cpuRequest, nested(t, c, unstructured.NestedString, "spec", "resources", "requests", "cpu"))
			require.Equal(t, want.memory, nested(t, c, unstructured.NestedString, "spec", "resources", "requests", "memory"))
			require.Equal(t, want.cpuLimit, nested(t, c, unstructured.NestedString, "spec", "resources", "limits", "cpu"))
			require.Equal(t, want.memory, nested(t, c, unstructured.NestedString, "spec", "resources", "limits", "memory"))
			params := nested(t, c, unstructured.NestedStringMap, "spec", "postgresql", "parameters")
			require.Equal(t, want.maxConnections, params["max_connections"])
			require.Equal(t, want.sharedBuffers, params["shared_buffers"])
		})
	}
}

func TestDatabasePlans_sharedBuffersStaysAtAQuarterOfTheMemoryLimit(t *testing.T) {
	// The spike (D2) showed CNPG's default 128MB takes half of a 256Mi limit.
	for plan, spec := range databasePlans {
		t.Run(string(plan), func(t *testing.T) {
			require.Equal(t, spec.memoryMiB/4, spec.sharedBuffersMiB)
		})
	}
}

func TestBuildCluster_highAvailabilityRunsThreeInstancesWithOneSyncReplica(t *testing.T) {
	// Arrange
	db := testDatabase(func(d *paasv1beta1.Database) { d.Spec.HighAvailability = true })

	// Act
	c, err := buildCluster(db, Config{DatabaseRequireAntiAffinity: true})

	// Assert
	require.NoError(t, err)
	require.Equal(t, int64(3), nested(t, c, unstructured.NestedInt64, "spec", "instances"))
	require.Equal(t, map[string]any{"method": "any", "number": int64(1), "dataDurability": "preferred"},
		nested(t, c, unstructured.NestedMap, "spec", "postgresql", "synchronous"))
	require.Equal(t, "required", nested(t, c, unstructured.NestedString, "spec", "affinity", "podAntiAffinityType"))
}

func TestBuildCluster_antiAffinityIsPreferredUnlessRequired(t *testing.T) {
	// Arrange: the single-worker dev cluster could never place three required replicas
	db := testDatabase(func(d *paasv1beta1.Database) { d.Spec.HighAvailability = true })

	// Act
	c, err := buildCluster(db, Config{})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "preferred", nested(t, c, unstructured.NestedString, "spec", "affinity", "podAntiAffinityType"))
}

func TestBuildCluster_pinsTheImageToTheMajorVersionOfTheConfiguredRepository(t *testing.T) {
	// Arrange
	db := testDatabase(func(d *paasv1beta1.Database) { d.Spec.Version = "18" })

	// Act
	c, err := buildCluster(db, Config{DatabaseImageRepository: "registry.example/postgres"})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "registry.example/postgres:18-standard-trixie", nested(t, c, unstructured.NestedString, "spec", "imageName"))
}

func TestBuildCluster_bootstrapsAFreshDatabaseOwnedByTheAppRole(t *testing.T) {
	// Act
	c, err := buildCluster(testDatabase(nil), Config{})

	// Assert
	require.NoError(t, err)
	require.Equal(t, "app", nested(t, c, unstructured.NestedString, "spec", "bootstrap", "initdb", "database"))
	require.Equal(t, "app", nested(t, c, unstructured.NestedString, "spec", "bootstrap", "initdb", "owner"))
}

func TestBuildCluster_hibernationAnnotationFollowsSuspended(t *testing.T) {
	for suspended, want := range map[bool]string{true: "on", false: "off"} {
		db := testDatabase(func(d *paasv1beta1.Database) { d.Spec.Suspended = suspended })

		c, err := buildCluster(db, Config{})

		require.NoError(t, err)
		require.Equal(t, want, c.GetAnnotations()[annotationCNPGHibernation])
	}
}

func TestBuildCluster_withoutBackupsThereIsNoPlugin(t *testing.T) {
	// Act
	c, err := buildCluster(testDatabase(nil), Config{})

	// Assert
	require.NoError(t, err)
	_, found, _ := unstructured.NestedFieldNoCopy(c.Object, "spec", "plugins")
	require.False(t, found)
}

func TestBuildCluster_withAnObjectStoreArchivesWALThroughTheBarmanPlugin(t *testing.T) {
	// Act
	c, err := buildCluster(testDatabase(nil), Config{DatabaseBackupObjectStore: "database-backups"})

	// Assert
	require.NoError(t, err)
	plugins := nested(t, c, unstructured.NestedSlice, "spec", "plugins")
	require.Len(t, plugins, 1)
	plugin := plugins[0].(map[string]any)
	require.Equal(t, "barman-cloud.cloudnative-pg.io", plugin["name"])
	require.Equal(t, true, plugin["isWALArchiver"])
	require.Equal(t, map[string]any{"barmanObjectName": "database-backups"}, plugin["parameters"])
}

func TestBuildCluster_restoreRecoversFromTheSourceDatabasesBackups(t *testing.T) {
	// Arrange
	target := metav1.NewTime(time.Date(2026, 10, 17, 3, 0, 0, 0, time.UTC))
	db := testDatabase(func(d *paasv1beta1.Database) {
		d.Spec.RestoreFrom = &paasv1beta1.DatabaseRestoreSource{DatabaseID: "db-source0001", TargetTime: &target}
	})

	// Act
	c, err := buildCluster(db, Config{DatabaseBackupObjectStore: "database-backups"})

	// Assert
	require.NoError(t, err)
	_, hasInitdb, _ := unstructured.NestedFieldNoCopy(c.Object, "spec", "bootstrap", "initdb")
	require.False(t, hasInitdb)
	require.Equal(t, "origin", nested(t, c, unstructured.NestedString, "spec", "bootstrap", "recovery", "source"))
	require.Equal(t, "2026-10-17T03:00:00Z", nested(t, c, unstructured.NestedString, "spec", "bootstrap", "recovery", "recoveryTarget", "targetTime"))
	external := nested(t, c, unstructured.NestedSlice, "spec", "externalClusters")
	require.Len(t, external, 1)
	origin := external[0].(map[string]any)
	require.Equal(t, "origin", origin["name"])
	require.Equal(t, map[string]any{"name": "barman-cloud.cloudnative-pg.io", "parameters": map[string]any{
		"barmanObjectName": "database-backups", "serverName": "db-source0001",
	}}, origin["plugin"])
}

func TestBuildCluster_restoreToTheLatestOmitsTheRecoveryTarget(t *testing.T) {
	// Arrange
	db := testDatabase(func(d *paasv1beta1.Database) {
		d.Spec.RestoreFrom = &paasv1beta1.DatabaseRestoreSource{DatabaseID: "db-source0001"}
	})

	// Act
	c, err := buildCluster(db, Config{DatabaseBackupObjectStore: "database-backups"})

	// Assert
	require.NoError(t, err)
	_, found, _ := unstructured.NestedFieldNoCopy(c.Object, "spec", "bootstrap", "recovery", "recoveryTarget")
	require.False(t, found)
}

func TestBuildCluster_restoreWithoutBackupsConfiguredIsRefused(t *testing.T) {
	// Arrange
	db := testDatabase(func(d *paasv1beta1.Database) {
		d.Spec.RestoreFrom = &paasv1beta1.DatabaseRestoreSource{DatabaseID: "db-source0001"}
	})

	// Act
	_, err := buildCluster(db, Config{})

	// Assert
	require.ErrorIs(t, err, errBackupNotConfigured)
}

func TestBuildCluster_rejectsAPlanOrEngineItDoesNotKnow(t *testing.T) {
	cases := map[string]func(*paasv1beta1.Database){
		"plan":   func(d *paasv1beta1.Database) { d.Spec.Plan = "db.huge" },
		"engine": func(d *paasv1beta1.Database) { d.Spec.Engine = "MYSQL" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := buildCluster(testDatabase(mutate), Config{})

			require.Error(t, err)
		})
	}
}

func TestBuildScheduledBackup_runsDailyAtAMinuteDerivedFromTheDatabase(t *testing.T) {
	// Act
	a := buildScheduledBackup(testDatabase(nil))
	b := buildScheduledBackup(testDatabase(func(d *paasv1beta1.Database) { d.Name = "db-bbbbbbbbbb" }))

	// Assert
	require.Equal(t, DatabaseScheduledBackupGVK, a.GroupVersionKind())
	require.Equal(t, dbName, a.GetName())
	require.Equal(t, "plugin", nested(t, a, unstructured.NestedString, "spec", "method"))
	require.Equal(t, "barman-cloud.cloudnative-pg.io", nested(t, a, unstructured.NestedString, "spec", "pluginConfiguration", "name"))
	require.Equal(t, dbName, nested(t, a, unstructured.NestedString, "spec", "cluster", "name"))
	// CNPG cron has a leading seconds field: "second minute hour day month weekday".
	require.Regexp(t, `^0 \d{1,2} \d{1,2} \* \* \*$`, nested(t, a, unstructured.NestedString, "spec", "schedule"))
	require.NotEqual(t, nested(t, a, unstructured.NestedString, "spec", "schedule"), nested(t, b, unstructured.NestedString, "spec", "schedule"),
		"two Databases must not share a backup time")
}

func TestBuildScheduledBackup_isStableForTheSameDatabase(t *testing.T) {
	first := buildScheduledBackup(testDatabase(nil))
	second := buildScheduledBackup(testDatabase(nil))

	require.Equal(t, first.Object["spec"], second.Object["spec"])
}

func TestBuildDatabaseNetworkPolicy_letsOnlyTheOperatorReachTheInstanceManager(t *testing.T) {
	// Act
	p := buildDatabaseNetworkPolicy(testDatabase(nil), Config{})

	// Assert
	require.Equal(t, dbName+"-cnpg", p.Name)
	require.Equal(t, map[string]string{"cnpg.io/cluster": dbName}, p.Spec.PodSelector.MatchLabels)
	require.Len(t, p.Spec.Ingress, 1)
	require.Equal(t, "cnpg-system", p.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels[nameLabelKey])
	require.Equal(t, int32(8000), p.Spec.Ingress[0].Ports[0].Port.IntVal)
	require.Empty(t, p.Spec.Egress, "the kube-apiserver egress is a CiliumClusterwideNetworkPolicy (deploy/cluster/cilium)")
	require.Equal(t, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}, p.Spec.PolicyTypes)
}

func TestBuildDatabaseNetworkPolicy_usesTheConfiguredOperatorNamespace(t *testing.T) {
	// Act
	p := buildDatabaseNetworkPolicy(testDatabase(nil), Config{DatabaseOperatorNamespace: "cnpg"})

	// Assert
	require.Equal(t, "cnpg", p.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels[nameLabelKey])
}

func TestBuildDatabaseNetworkPolicy_letsPrometheusScrapeTheExporterOnlyWhenItsNamespaceIsConfigured(t *testing.T) {
	// Act
	without := buildDatabaseNetworkPolicy(testDatabase(nil), Config{})
	with := buildDatabaseNetworkPolicy(testDatabase(nil), Config{PrometheusNamespace: "monitoring"})

	// Assert
	require.Len(t, without.Spec.Ingress, 1, "no scrape rule without PLATFORM_PROMETHEUS_NAMESPACE")
	require.Len(t, with.Spec.Ingress, 2)
	scrape := with.Spec.Ingress[1]
	require.Len(t, scrape.From, 1)
	require.Equal(t, "monitoring", scrape.From[0].NamespaceSelector.MatchLabels[nameLabelKey])
	require.Len(t, scrape.Ports, 1)
	require.Equal(t, int32(9187), scrape.Ports[0].Port.IntVal, "the exporter port only, not Postgres")
	require.Equal(t, "cnpg-system", with.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels[nameLabelKey], "the operator rule is unchanged")
}

func TestBuildCluster_managesTheOwnerRolePasswordFromTheAppSecret(t *testing.T) {
	// Arrange: RotateDatabaseCredentials rewrites <name>-app; only a managed role
	// makes CNPG apply that password to Postgres.
	db := testDatabase(nil)

	// Act
	c, err := buildCluster(db, Config{})

	// Assert
	require.NoError(t, err)
	roles := nested(t, c, unstructured.NestedSlice, "spec", "managed", "roles")
	require.Equal(t, []any{map[string]any{
		"name":           "app",
		"ensure":         "present",
		"login":          true,
		"passwordSecret": map[string]any{"name": dbName + "-app"},
	}}, roles)
}

func backupConfig() Config {
	return Config{
		DatabaseBackupObjectStore:       "database-backups",
		DatabaseBackupEndpointURL:       "http://seaweedfs-s3.paas-storage.svc:8333",
		DatabaseBackupCredentialsSecret: "database-backup-s3",
	}
}

func TestBuildObjectStore_putsEachProjectUnderItsOwnPrefixOfTheSystemBucket(t *testing.T) {
	// Arrange
	db := testDatabase(nil)

	// Act
	store := buildObjectStore(db, backupConfig())

	// Assert
	require.Equal(t, DatabaseObjectStoreGVK, store.GroupVersionKind())
	require.Equal(t, "database-backups", store.GetName())
	require.Equal(t, dbNamespace, store.GetNamespace())
	require.Equal(t, "7d", nested(t, store, unstructured.NestedString, "spec", "retentionPolicy"))
	require.Equal(t, "s3://sys-database-backups/p1", nested(t, store, unstructured.NestedString, "spec", "configuration", "destinationPath"),
		"the Cluster's serverName (the Database id) adds the second path segment")
	require.Equal(t, "http://seaweedfs-s3.paas-storage.svc:8333", nested(t, store, unstructured.NestedString, "spec", "configuration", "endpointURL"))
	require.Equal(t, "database-backup-s3", nested(t, store, unstructured.NestedString, "spec", "configuration", "s3Credentials", "accessKeyId", "name"))
	require.Equal(t, "database-backup-s3", nested(t, store, unstructured.NestedString, "spec", "configuration", "s3Credentials", "secretAccessKey", "name"))
}

func TestBuildObjectStore_readsTheSessionTokenOfTheTemporaryCredentials(t *testing.T) {
	// Arrange
	db := testDatabase(nil)

	// Act
	store := buildObjectStore(db, backupConfig())

	// Assert
	// The Storage Service issues STS credentials (ADR-0092), which are useless without the token.
	require.Equal(t, "database-backup-s3", nested(t, store, unstructured.NestedString, "spec", "configuration", "s3Credentials", "sessionToken", "name"))
	require.Equal(t, "ACCESS_SESSION_TOKEN", nested(t, store, unstructured.NestedString, "spec", "configuration", "s3Credentials", "sessionToken", "key"))
}

func TestBuildObjectStore_usesTheConfiguredBucket(t *testing.T) {
	// Arrange
	cfg := backupConfig()
	cfg.DatabaseBackupBucket = "sys-database-other"

	// Act
	store := buildObjectStore(testDatabase(nil), cfg)

	// Assert
	require.Equal(t, "s3://sys-database-other/p1", nested(t, store, unstructured.NestedString, "spec", "configuration", "destinationPath"))
}

func TestBuildObjectStore_isTheSameForEveryDatabaseOfTheProject(t *testing.T) {
	// Arrange: two Databases in one Namespace share one store, so one must not fight the other
	a := buildObjectStore(testDatabase(nil), backupConfig())
	b := buildObjectStore(testDatabase(func(d *paasv1beta1.Database) { d.Name = "db-bbbbbbbbbb" }), backupConfig())

	// Assert
	require.Equal(t, a.Object, b.Object)
}

// COPY ... PROGRAM, reading server files and untrusted languages are closed to
// the tenant's role only by PostgreSQL's defaults for a role that is not a
// superuser and holds no predefined role. Nothing here may widen it (ARCH-L15).
func TestBuildCluster_givesTheTenantRoleNothingBeyondLogin(t *testing.T) {
	// Act
	c, err := buildCluster(testDatabase(nil), Config{})

	// Assert
	require.NoError(t, err)
	roles := nested(t, c, unstructured.NestedSlice, "spec", "managed", "roles")
	require.Len(t, roles, 1)
	role, ok := roles[0].(map[string]any)
	require.True(t, ok)
	keys := make([]string, 0, len(role))
	for k := range role {
		keys = append(keys, k)
	}
	require.ElementsMatch(t, []string{"name", "ensure", "login", "passwordSecret"}, keys)
	initdb := nested(t, c, unstructured.NestedMap, "spec", "bootstrap", "initdb")
	require.ElementsMatch(t, []string{"database", "owner"}, slices.Collect(maps.Keys(initdb)), "no SQL runs at initdb")
}
