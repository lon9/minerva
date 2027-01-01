package devcluster

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/workloadid"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/orchestrator"
)

const (
	databaseReadyWait = 4 * time.Minute
	databasePoll      = 3 * time.Second
	// The Barman ObjectStore every Namespace gets, its credentials Secret, and the dev SeaweedFS
	// S3 it archives to. The same values as the stack's own Orchestrator: it reconciles these
	// Databases too, and with any difference the two rewrite the ObjectStore in turn.
	backupObjectStore       = "database-backups"
	backupCredentialsSecret = "database-backup-s3"
	storageS3Endpoint       = "http://seaweedfs-s3.paas-storage.svc.cluster.local:8333"
	backupBucket            = "sys-database-backups"
)

// requireDatabaseInfra skips unless the CloudNativePG operator and the paas
// Database CRD are installed; `make dev-cluster-up` installs the latter.
func (c *cluster) requireDatabaseInfra(ctx context.Context, t *testing.T) {
	t.Helper()
	probe := &paasv1beta1.DatabaseList{}
	if err := c.ctrl.List(ctx, probe, client.Limit(1)); err != nil {
		t.Skipf("Database CRD (databases.paas.dev) is not installed: %v", err)
	}
	if _, err := c.typed.Discovery().ServerResourcesForGroupVersion("postgresql.cnpg.io/v1"); err != nil {
		t.Skipf("CloudNativePG is not installed (docs/spikes/database-service-spike-results.md): %v", err)
	}
	if _, err := c.typed.Discovery().ServerResourcesForGroupVersion("cilium.io/v2"); err != nil {
		t.Skipf("Cilium CRDs are not installed: %v", err)
	}
	var policy unstructured.Unstructured
	policy.SetAPIVersion("cilium.io/v2")
	policy.SetKind("CiliumClusterwideNetworkPolicy")
	if err := c.ctrl.Get(ctx, client.ObjectKey{Name: "database-apiserver-egress"}, &policy); err != nil {
		t.Skipf("deploy/cluster/cilium/database-apiserver-egress.yaml is not applied; rerun `make dev-cluster-up`: %v", err)
	}
}

// requireBarmanCloud skips unless the Barman Cloud plugin's CRDs are installed: the
// Database reconciler writes an ObjectStore into every Namespace once backups are on.
func (c *cluster) requireBarmanCloud(t *testing.T) {
	t.Helper()
	if _, err := c.typed.Discovery().ServerResourcesForGroupVersion("barmancloud.cnpg.io/v1"); err != nil {
		t.Skipf("the Barman Cloud plugin (barmancloud.cnpg.io/v1) is not installed; install deploy/helm/plugin-barman-cloud: %v", err)
	}
}

func (c *cluster) databaseConfig(backup bool) orchestrator.Config {
	cfg := c.config
	cfg.DatabaseEnabled = true
	if backup {
		cfg.DatabaseBackupObjectStore = backupObjectStore
		cfg.DatabaseBackupEndpointURL = storageS3Endpoint
		cfg.DatabaseBackupCredentialsSecret = backupCredentialsSecret
	}
	return cfg
}

// driveDatabase runs the real DatabaseReconciler (and re-reconciles the
// Environment, as its Database watch would) until check passes.
func (c *cluster) driveDatabase(ctx context.Context, t *testing.T, cfg orchestrator.Config, envName string, key types.NamespacedName, check func(*paasv1beta1.Database) bool) *paasv1beta1.Database {
	t.Helper()
	dbRec := &orchestrator.DatabaseReconciler{Client: c.ctrl, Config: cfg}
	envRec := &orchestrator.EnvironmentReconciler{Client: c.ctrl, Config: cfg}
	var (
		db   paasv1beta1.Database
		last paasv1beta1.DatabasePhase
	)
	require.Eventually(t, func() bool {
		_, _ = envRec.Reconcile(ctx, ctrl.Request{Name: envName})
		if _, err := dbRec.Reconcile(ctx, ctrl.Request{NamespacedName: key}); err != nil {
			t.Logf("reconcile database: %v", err)
			return false
		}
		if err := c.ctrl.Get(ctx, key, &db); err != nil {
			return false
		}
		if db.Status.Phase != last {
			last = db.Status.Phase
			t.Logf("database %s phase=%q readyInstances=%d conditions=%v", key.Name, last, db.Status.ReadyInstances, db.Status.Conditions)
		}
		return check(&db)
	}, databaseReadyWait, databasePoll, "database %s never reached the wanted state", key.Name)
	return &db
}

func newTestDatabase(projectID, environmentID string) *paasv1beta1.Database {
	return &paasv1beta1.Database{
		Name: workloadid.New(workloadid.Database), Namespace: paasv1beta1.NamespaceName(environmentID),
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     projectID,
			paasv1beta1.LabelEnvironmentID: environmentID,
		},
		Spec: paasv1beta1.DatabaseSpec{
			Name: "e2e", DisplayName: "e2e", Engine: paasv1beta1.DatabaseEnginePostgres, Version: "17",
			Plan: paasv1beta1.DatabasePlanNano, StorageGB: 1,
		},
	}
}

// provisionedDatabase is a db.nano that reached Ready on the real operator.
type provisionedDatabase struct {
	c                        *cluster
	cfg                      orchestrator.Config
	projectID, environmentID string
	envName                  string
	db                       *paasv1beta1.Database
	service                  *database.Service
}

// echoDirectory stands in for Project Service: every Environment exists in the project asked
// about (the test created its CRD already, so the service only confirms it).
type echoDirectory struct{}

func (echoDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	return envensure.Info{ID: environmentID, ProjectID: projectID, Name: "e2e"}, nil
}

func provisionDatabase(ctx context.Context, t *testing.T, backup bool, change ...func(*paasv1beta1.DatabaseSpec)) *provisionedDatabase {
	t.Helper()
	c := connectCluster(t)
	c.requireDatabaseInfra(ctx, t)
	if backup {
		c.requireBarmanCloud(t)
	}
	projectID, environmentID := c.environmentIDs(ctx, t)
	if backup {
		c.prepareBackupStorage(ctx, t, paasv1beta1.NamespaceName(environmentID))
	}
	db := newTestDatabase(projectID, environmentID)
	for _, apply := range change {
		apply(&db.Spec)
	}
	require.NoError(t, c.ctrl.Create(ctx, db))
	p := &provisionedDatabase{
		c: c, cfg: c.databaseConfig(backup), projectID: projectID, environmentID: environmentID,
		envName: paasv1beta1.NamespaceName(environmentID), db: db,
		service: database.NewService(c.ctrl, echoDirectory{}),
	}
	p.cleanupOnExit(t)
	p.drive(ctx, t, paasv1beta1.DatabasePhaseReady)
	return p
}

// databaseShutdownWait covers the removal of an instance Pod. PostgreSQL first waits for open
// sessions to end (CNPG's smartShutdownTimeout, 180s by default), and a Database deleted or
// stopped while its first base backup runs uses all of that before the fast shutdown.
const databaseShutdownWait = 5 * time.Minute

// cleanupOnExit deletes the Database and runs its finalizer, as the Orchestrator would.
func (p *provisionedDatabase) cleanupOnExit(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		bg := context.Background()
		_ = p.c.ctrl.Delete(bg, p.db)
		dbRec := &orchestrator.DatabaseReconciler{Client: p.c.ctrl, Config: p.cfg}
		require.Eventually(t, func() bool {
			_, _ = dbRec.Reconcile(bg, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p.db)})
			return apierrors.IsNotFound(p.c.ctrl.Get(bg, client.ObjectKeyFromObject(p.db), &paasv1beta1.Database{}))
		}, databaseShutdownWait, databasePoll, "database %s was not removed after the test", p.db.Name)
	})
}

// sibling is another Database of the same Environment, driven with the same configuration.
func (p *provisionedDatabase) sibling(t *testing.T, db *paasv1beta1.Database) *provisionedDatabase {
	t.Helper()
	q := *p
	q.db = db
	q.cleanupOnExit(t)
	return &q
}

// prepareBackupStorage creates the system bucket and the credentials Secret the Barman
// ObjectStore reads. In a real cluster the Storage Service and the credential sidecar do this
// (ADR-0092); here the dev SeaweedFS admin identity stands in.
func (c *cluster) prepareBackupStorage(ctx context.Context, t *testing.T, namespace string) {
	t.Helper()
	var s3 corev1.Secret
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKey{Namespace: "paas-storage", Name: "seaweedfs-s3"}, &s3))
	var conf struct {
		Identities []struct {
			Credentials []struct {
				AccessKey string `json:"accessKey"`
				SecretKey string `json:"secretKey"`
			} `json:"credentials"`
		} `json:"identities"`
	}
	require.NoError(t, json.Unmarshal(s3.Data["s3.json"], &conf))
	require.NotEmpty(t, conf.Identities)
	require.NotEmpty(t, conf.Identities[0].Credentials)
	cred := conf.Identities[0].Credentials[0]

	_, err := c.execOutput(ctx, "paas-storage", "seaweedfs-master-0", "",
		"sh", "-c", fmt.Sprintf("echo 's3.bucket.create -name %s' | weed shell -master=localhost:9333", backupBucket))
	if err != nil {
		require.Contains(t, err.Error(), "already exists", "create bucket")
	}
	require.NoError(t, c.ctrl.Create(ctx, &corev1.Secret{
		Name: backupCredentialsSecret, Namespace: namespace,
		// The ObjectStore also reads ACCESS_SESSION_TOKEN (the credential sidecar writes STS
		// credentials); the admin identity is static, so its token is empty.
		StringData: map[string]string{"ACCESS_KEY_ID": cred.AccessKey, "ACCESS_SECRET_KEY": cred.SecretKey, "ACCESS_SESSION_TOKEN": ""},
	}))
}

func (p *provisionedDatabase) drive(ctx context.Context, t *testing.T, phase paasv1beta1.DatabasePhase) *paasv1beta1.Database {
	t.Helper()
	return p.driveUntil(ctx, t, func(d *paasv1beta1.Database) bool {
		return d.Status.Phase == phase && d.Status.ObservedGeneration == d.Generation
	})
}

func (p *provisionedDatabase) driveUntil(ctx context.Context, t *testing.T, check func(*paasv1beta1.Database) bool) *paasv1beta1.Database {
	t.Helper()
	return p.c.driveDatabase(ctx, t, p.cfg, p.envName, client.ObjectKeyFromObject(p.db), check)
}

// psql runs a statement inside the primary's postgres container, over the local
// socket as the postgres OS user, or over TCP+TLS as app when a password is given.
func (p *provisionedDatabase) psql(ctx context.Context, password, statement string) (string, error) {
	cmd := []string{"psql", "-U", "postgres", "-d", "app", "-tAc", statement}
	if password != "" {
		cmd = []string{"env", "PGPASSWORD=" + password, "psql", "host=127.0.0.1 port=5432 dbname=app user=app sslmode=require", "-tAc", statement}
	}
	return p.c.execOutput(ctx, p.db.Namespace, p.db.Name+"-1", "postgres", cmd...)
}

func (p *provisionedDatabase) appPassword(ctx context.Context, t *testing.T) string {
	t.Helper()
	var secret corev1.Secret
	key := client.ObjectKey{Namespace: p.db.Namespace, Name: paasv1beta1.DatabaseAppSecretName(p.db.Name)}
	require.NoError(t, p.c.ctrl.Get(ctx, key, &secret))
	return string(secret.Data["password"])
}

// execOutput runs a command in a container and returns its stdout.
func (c *cluster) execOutput(ctx context.Context, ns, pod, container string, command ...string) (string, error) {
	req := c.typed.CoreV1().RESTClient().Post().Resource("pods").Namespace(ns).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: container, Command: command, Stdout: true, Stderr: true,
		}, clientgoscheme.ParameterCodec)
	exe, err := remotecommand.NewSPDYExecutor(c.cfg, "POST", req.URL())
	if err != nil {
		return "", err
	}
	var out, errOut bytes.Buffer
	if err := exe.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: &out, Stderr: &errOut}); err != nil {
		return strings.TrimSpace(out.String()), fmt.Errorf("exec in %s/%s: %w (stderr: %s)", ns, pod, err, strings.TrimSpace(errOut.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// A db.nano Database reaches Ready on the real operator and Cilium: the
// Environment quota admits the instance Pod and PVC, the PodSecurity/gVisor
// admission policies admit it, and the instance manager reaches the apiserver.
func TestDatabase_RealOperatorProvisionsAReadyInstance(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	// Act
	p := provisionDatabase(ctx, t, false)

	// Assert
	got := p.drive(ctx, t, paasv1beta1.DatabasePhaseReady)
	require.Equal(t, int32(1), got.Status.ReadyInstances)
	require.NotNil(t, got.Status.Endpoint)
	require.Equal(t, p.db.Name+"-rw."+p.db.Namespace+".svc", got.Status.Endpoint.Host)
}

// RotateDatabaseCredentials rewrites the Secret; the managed role makes CNPG
// run ALTER ROLE, so the new password works and the old one stops (todo Phase 3).
func TestDatabase_RealOperatorAppliesARotatedPassword(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// Arrange
	p := provisionDatabase(ctx, t, false)
	oldPassword := p.appPassword(ctx, t)
	require.NotEmpty(t, oldPassword)
	out, err := p.psql(ctx, oldPassword, "select current_user")
	require.NoError(t, err, "the initdb password must work over TLS before rotating")
	require.Equal(t, "app", out)

	// Act
	require.NoError(t, p.service.RotateDatabaseCredentials(ctx, p.projectID, p.environmentID, p.db.Name))

	// Assert
	newPassword := p.appPassword(ctx, t)
	require.NotEqual(t, oldPassword, newPassword)
	require.Eventually(t, func() bool {
		got, err := p.psql(ctx, newPassword, "select current_user")
		return err == nil && got == "app"
	}, 2*time.Minute, databasePoll, "CNPG never applied the rotated password")
	_, err = p.psql(ctx, oldPassword, "select 1")
	require.Error(t, err, "the old password must stop working")
}

// Stopping hibernates the cluster (Pods gone, PVC and data kept) and starting
// brings it back with the same data (spike D4, now through the reconciler).
func TestDatabase_RealOperatorKeepsDataAcrossStopAndStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	// Arrange
	p := provisionDatabase(ctx, t, false)
	_, err := p.psql(ctx, "", "create table kept(v text); insert into kept values ('before-stop')")
	require.NoError(t, err)

	// Act: stop
	_, err = p.service.StopDatabase(ctx, p.projectID, p.environmentID, p.db.Name)
	require.NoError(t, err)
	stopped := p.drive(ctx, t, paasv1beta1.DatabasePhaseStopped)

	// Assert: no instance, volume kept
	require.Zero(t, stopped.Status.ReadyInstances)
	var pvcs corev1.PersistentVolumeClaimList
	require.NoError(t, p.c.ctrl.List(ctx, &pvcs, client.InNamespace(p.db.Namespace)))
	require.Len(t, pvcs.Items, 1)
	var pods corev1.PodList
	require.Eventually(t, func() bool {
		return p.c.ctrl.List(ctx, &pods, client.InNamespace(p.db.Namespace), client.MatchingLabels{"cnpg.io/cluster": p.db.Name}) == nil && len(pods.Items) == 0
	}, databaseShutdownWait, databasePoll, "instance Pods still present while stopped")

	// Act: start
	_, err = p.service.StartDatabase(ctx, p.projectID, p.environmentID, p.db.Name)
	require.NoError(t, err)
	p.drive(ctx, t, paasv1beta1.DatabasePhaseReady)

	// Assert
	require.Eventually(t, func() bool {
		got, err := p.psql(ctx, "", "select v from kept")
		return err == nil && got == "before-stop"
	}, 2*time.Minute, databasePoll, "the row written before the stop is gone")
}

// A plan change rewrites the Cluster's resources; CNPG rolls the instance Pod to apply them and
// the data survives the restart. A storage_gb above the new plan's cap is refused up front.
func TestDatabase_RealOperatorAppliesAPlanChangeAndKeepsData(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	// Arrange
	p := provisionDatabase(ctx, t, false)
	_, err := p.psql(ctx, "", "create table kept(v text); insert into kept values ('before-plan-change')")
	require.NoError(t, err)

	// Act
	_, err = p.service.UpdateDatabase(ctx, database.UpdateInput{
		ProjectID: p.projectID, EnvironmentID: p.environmentID, DatabaseID: p.db.Name,
		Resource:   &databasev1.Database{Plan: databasev1.DatabasePlan_DATABASE_PLAN_SMALL, Etag: p.etag(ctx, t)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"plan"}},
	})
	require.NoError(t, err)
	got := p.drive(ctx, t, paasv1beta1.DatabasePhaseReady)

	// Assert: the Cluster carries small's resources and the instance is ready again
	require.Equal(t, paasv1beta1.DatabasePlanSmall, got.Spec.Plan)
	require.Equal(t, int32(1), got.Status.ReadyInstances)
	cluster := &unstructured.Unstructured{}
	cluster.SetAPIVersion("postgresql.cnpg.io/v1")
	cluster.SetKind("Cluster")
	require.NoError(t, p.c.ctrl.Get(ctx, client.ObjectKeyFromObject(p.db), cluster))
	memory, _, err := unstructured.NestedString(cluster.Object, "spec", "resources", "limits", "memory")
	require.NoError(t, err)
	require.Equal(t, "1Gi", memory)
	require.Eventually(t, func() bool {
		out, err := p.psql(ctx, "", "select v from kept")
		return err == nil && out == "before-plan-change"
	}, 2*time.Minute, databasePoll, "the row written before the plan change is gone")

	// Assert: storage beyond a plan's cap is refused
	_, err = p.service.UpdateDatabase(ctx, database.UpdateInput{
		ProjectID: p.projectID, EnvironmentID: p.environmentID, DatabaseID: p.db.Name,
		Resource:   &databasev1.Database{Plan: databasev1.DatabasePlan_DATABASE_PLAN_NANO, StorageGb: 11, Etag: p.etag(ctx, t)},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"plan", "storage_gb"}},
	})
	require.Error(t, err)
}

// awaitBackup waits for the named backup, or for any backup when name is empty, to complete.
func (p *provisionedDatabase) awaitBackup(ctx context.Context, t *testing.T, name string) {
	t.Helper()
	require.Eventually(t, func() bool {
		backups, _, err := p.service.ListBackups(ctx, p.projectID, p.environmentID, p.db.Name, 50, "")
		if err != nil {
			return false
		}
		for _, b := range backups {
			if name != "" && b.Name != name {
				continue
			}
			require.NotEqual(t, database.BackupFailed, b.Phase, "backup %s failed: %s", b.Name, b.Error)
			if b.Phase == database.BackupCompleted {
				return true
			}
		}
		return false
	}, 5*time.Minute, databasePoll, "backup %q never completed", name)
}

// utcNow is the database's own clock, in a form time.Parse reads back.
func (p *provisionedDatabase) utcNow(ctx context.Context, t *testing.T) time.Time {
	t.Helper()
	out, err := p.psql(ctx, "", `select to_char(clock_timestamp() at time zone 'utc', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`)
	require.NoError(t, err)
	at, err := time.Parse(time.RFC3339Nano, out)
	require.NoError(t, err)
	return at
}

// archiveCurrentWAL closes the WAL segment holding the latest commits and waits until the
// archiver has shipped it, so a restore may target any commit made so far (spike D5, trap 1).
func (p *provisionedDatabase) archiveCurrentWAL(ctx context.Context, t *testing.T) {
	t.Helper()
	segment, err := p.psql(ctx, "", "select pg_walfile_name(pg_current_wal_lsn())")
	require.NoError(t, err)
	_, err = p.psql(ctx, "", "select pg_switch_wal()")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		out, err := p.psql(ctx, "", fmt.Sprintf("select coalesce(last_archived_wal >= '%s', false) from pg_stat_archiver", segment))
		return err == nil && out == "t"
	}, 2*time.Minute, databasePoll, "WAL segment %s was never archived", segment)
}

// A base backup plus archived WAL restores into a NEW Database at a chosen point in time:
// the rows committed before the target are there, the ones after are not (spike D5, now
// through the Orchestrator's ObjectStore/Cluster, the service's TriggerBackup and restore_from).
func TestDatabase_RealOperatorRestoresToAPointInTime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	// Arrange: a source with a completed base backup and rows on both sides of the target
	source := provisionDatabase(ctx, t, true, func(s *paasv1beta1.DatabaseSpec) {
		s.Extensions = []paasv1beta1.DatabaseExtension{paasv1beta1.DatabaseExtensionVector}
	})
	_, err := source.psql(ctx, "", "create table kept(v text); insert into kept values ('before-backup')")
	require.NoError(t, err)
	_, err = source.psql(ctx, source.appPassword(ctx, t), "create table items(id int, e vector(2)); "+
		"insert into items values (1,'[0,0]'),(2,'[5,5]'); create index on items using hnsw (e vector_l2_ops)")
	require.NoError(t, err)
	// The ScheduledBackup is immediate, so the first backup is already running; a manual one is refused meanwhile.
	source.awaitBackup(ctx, t, "")
	manual, err := source.service.TriggerBackup(ctx, source.projectID, source.environmentID, source.db.Name)
	require.NoError(t, err)
	require.True(t, manual.Manual)
	source.awaitBackup(ctx, t, manual.Name)
	source.driveUntil(ctx, t, func(d *paasv1beta1.Database) bool { return d.Status.EarliestRecoveryPoint != nil })

	_, err = source.psql(ctx, "", "insert into kept values ('before-target')")
	require.NoError(t, err)
	// target_time is a whole-second timestamp (metav1.Time), so leave a second between the commit
	// and the target for the truncation to stay after it.
	time.Sleep(1100 * time.Millisecond)
	target := source.utcNow(ctx, t).Truncate(time.Second)
	time.Sleep(2 * time.Second)
	_, err = source.psql(ctx, "", "insert into kept values ('after-target')")
	require.NoError(t, err)
	source.archiveCurrentWAL(ctx, t)

	// Act: restore into a new Database
	restored, err := source.service.CreateDatabase(ctx, database.CreateInput{
		ProjectID: source.projectID, EnvironmentID: source.environmentID, Name: "restored", DisplayName: "restored",
		Plan: paasv1beta1.DatabasePlanNano, StorageGB: source.db.Spec.StorageGB,
		RestoreFrom: &database.RestoreInput{DatabaseID: source.db.Name, TargetTime: &target},
	})
	require.NoError(t, err)
	copy := source.sibling(t, restored)
	copy.drive(ctx, t, paasv1beta1.DatabasePhaseReady)

	// Assert
	rows, err := copy.psql(ctx, "", "select string_agg(v, ',' order by v) from kept")
	require.NoError(t, err)
	require.Equal(t, "before-backup,before-target", rows, "rows after the target must not be restored")
	var secret corev1.Secret
	require.NoError(t, copy.c.ctrl.Get(ctx, client.ObjectKey{Namespace: restored.Namespace, Name: paasv1beta1.DatabaseAppSecretName(restored.Name)}, &secret),
		"CNPG must create <id>-app for a restored cluster too")

	// Assert: the extension came along without being asked for, and is still the platform's
	require.Equal(t, source.db.Spec.Extensions, restored.Spec.Extensions)
	password := copy.appPassword(ctx, t)
	require.Eventually(t, func() bool {
		nearest, err := copy.psql(ctx, password, "select id from items order by e <-> '[4,4]' limit 1")
		if err != nil {
			t.Logf("query the restored vectors as the owner: %v", err)
		}
		return err == nil && nearest == "2"
	}, time.Minute, databasePoll, "the owner must be able to use the restored vectors")
	_, err = copy.psql(ctx, password, "drop extension vector cascade")
	require.ErrorContains(t, err, "must be owner of extension vector")
}

// A workload Pod in the Environment reaches the Database the way an Application with a
// database_ref does: credentials from the Database's own Secrets through secretKeyRef (the
// same SecretSource mapping buildEnv uses), over TLS with the CA verified (todo Phase 4).
func TestDatabase_WorkloadPodReadsAndWritesThroughSecretRefs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// Arrange
	p := provisionDatabase(ctx, t, false)
	var primary corev1.Pod
	require.NoError(t, p.c.ctrl.Get(ctx, client.ObjectKey{Namespace: p.db.Namespace, Name: p.db.Name + "-1"}, &primary))
	var image string
	for _, c := range primary.Spec.Containers {
		if c.Name == "postgres" {
			image = c.Image
		}
	}
	require.NotEmpty(t, image)
	envRef := func(name string, key paasv1beta1.DatabaseCredentialKey) corev1.EnvVar {
		secret, field := key.SecretSource(p.db.Name)
		return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			Name: secret, Key: field,
		}}}
	}
	// Environment Namespaces admit only gVisor, non-root Pods (ADR-0081); 26 is the postgres user.
	runtimeClass, no, yes, user := "gvisor", false, true, int64(26)
	// Ready is reported while CNPG may still restart Postgres once after initdb, so the client
	// retries the way an application would. The statements are idempotent for that reason.
	const script = `for i in $(seq 1 30); do
  psql "host=$DB_HOST port=$DB_PORT dbname=$DB_NAME user=$DB_USER sslmode=verify-full sslrootcert=/ca/ca.crt" -v ON_ERROR_STOP=1 -tA ` +
		`-c "create table if not exists kv(k text primary key, v text)" -c "insert into kv values ('hello','world') on conflict do nothing" ` +
		`-c "select v from kv where k='hello'" -c "show ssl" && exit 0
  sleep 2
done
exit 1`
	pod := &corev1.Pod{
		Name: "db-client", Namespace: p.db.Namespace,
		Spec: corev1.PodSpec{
			RestartPolicy:    corev1.RestartPolicyNever,
			RuntimeClassName: &runtimeClass,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: &yes, RunAsUser: &user,
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name: "client", Image: image, Command: []string{"sh", "-c", script},
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
				Env: []corev1.EnvVar{
					envRef("DB_HOST", paasv1beta1.DatabaseKeyHost), envRef("DB_PORT", paasv1beta1.DatabaseKeyPort),
					envRef("DB_NAME", paasv1beta1.DatabaseKeyDBName), envRef("DB_USER", paasv1beta1.DatabaseKeyUser),
					envRef("PGPASSWORD", paasv1beta1.DatabaseKeyPassword),
				},
				VolumeMounts: []corev1.VolumeMount{{Name: "ca", MountPath: "/ca", ReadOnly: true}},
			}},
			Volumes: []corev1.Volume{{Name: "ca",
				Secret: &corev1.SecretVolumeSource{SecretName: paasv1beta1.DatabaseCASecretName(p.db.Name)}}},
		},
	}

	// Act
	require.NoError(t, p.c.ctrl.Create(ctx, pod))
	t.Cleanup(func() { _ = p.c.ctrl.Delete(context.Background(), pod) })
	require.Eventually(t, func() bool {
		if err := p.c.ctrl.Get(ctx, client.ObjectKeyFromObject(pod), pod); err != nil {
			return false
		}
		return pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
	}, 3*time.Minute, databasePoll, "the client Pod never finished")

	// Assert
	logs, err := p.c.typed.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{}).DoRaw(ctx)
	require.NoError(t, err)
	require.Equal(t, corev1.PodSucceeded, pod.Status.Phase, "client output: %s", logs)
	require.Contains(t, string(logs), "world")
	require.Contains(t, string(logs), "on", "the connection must be TLS")
}

// etag reads the etag an update has to carry.
func (p *provisionedDatabase) etag(ctx context.Context, t *testing.T) string {
	t.Helper()
	db, err := p.service.GetDatabase(ctx, p.projectID, p.environmentID, p.db.Name)
	require.NoError(t, err)
	return etag.FromResourceVersion(db.ResourceVersion)
}
