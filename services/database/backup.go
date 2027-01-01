package database

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/databasetombstone"
	"github.com/lon9/minerva/pkg/pagetoken"
)

const (
	// LabelBackupTrigger labels the Backups TriggerBackup creates, which tells them from the
	// ones the daily ScheduledBackup creates.
	LabelBackupTrigger  = "paas.dev/backup-trigger"
	backupTriggerManual = "manual"

	// barmanPluginName is the Barman Cloud Plugin that takes the backups (ADR-0118).
	barmanPluginName = "barman-cloud.cloudnative-pg.io"
	// manualBackupTimeLayout makes a manual backup's name sort by time.
	manualBackupTimeLayout = "20060102150405"
)

// BackupGVK identifies CloudNativePG's Backup. It is handled unstructured so this service does
// not import CNPG's Go module for one CRD (the Orchestrator does the same for its Cluster).
var BackupGVK = schema.GroupVersionKind{Group: "postgresql.cnpg.io", Version: "v1", Kind: "Backup"}

// ClusterGVK identifies CloudNativePG's Cluster, which TriggerBackup reads to see whether the
// Orchestrator declared the backup plugin on it.
var ClusterGVK = schema.GroupVersionKind{Group: "postgresql.cnpg.io", Version: "v1", Kind: "Cluster"}

// BackupPhase is the part of a CNPG Backup's progress a caller cares about.
type BackupPhase int

const (
	BackupPending BackupPhase = iota + 1
	BackupRunning
	BackupCompleted
	BackupFailed
)

// inProgress reports a backup that has not finished, successfully or not.
func (p BackupPhase) inProgress() bool { return p == BackupPending || p == BackupRunning }

// phaseOfBackup maps CNPG's phase strings. A phase this build does not know is taken to be
// running, so an unfamiliar state never lets a second backup start on top of it.
func phaseOfBackup(phase string) BackupPhase {
	switch phase {
	case "", "pending":
		return BackupPending
	case "completed":
		return BackupCompleted
	case "failed", "walArchivingFailed":
		return BackupFailed
	default:
		return BackupRunning
	}
}

// Backup is one base backup of a Database.
type Backup struct {
	Name   string
	Phase  BackupPhase
	Manual bool
	// StartTime and StopTime are nil until the operator sets them.
	StartTime, StopTime *time.Time
	// Error is why a failed backup failed.
	Error string
}

// RestorePoints bounds what a restore can ask for. Both are nil until the first backup.
type RestorePoints struct {
	EarliestRecoveryPoint *time.Time
	LastSuccessfulBackup  *time.Time
}

// RestoreInput asks CreateDatabase to seed the new Database from another one's backups.
type RestoreInput struct {
	DatabaseID string
	// TargetTime is the point in time to recover to; nil means the latest.
	TargetTime *time.Time
}

// ListBackups pages through the Database's backups in name order. Scheduled backups are named
// <database>-<timestamp> and manual ones <database>-manual-<timestamp>, so a Database's own
// backups group by the kind of trigger and then by time.
func (s *Service) ListBackups(ctx context.Context, projectID, environmentID, databaseID string, pageSize int, pageToken string) ([]Backup, string, error) {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return nil, "", err
	}
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	backups, err := s.databaseBackups(ctx, db)
	if err != nil {
		return nil, "", err
	}
	start := sort.Search(len(backups), func(i int) bool { return backups[i].Name > after })
	backups = backups[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(backups) <= limit {
		return backups, "", nil
	}
	return backups[:limit], pagetoken.EncodeName(backups[limit-1].Name), nil
}

// databaseBackups lists the Backups whose cluster is the Database, sorted by name. A Namespace
// holds one Environment's Databases, so listing it whole and filtering is cheap.
func (s *Service) databaseBackups(ctx context.Context, db *paasv1beta1.Database) ([]Backup, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(BackupGVK)
	if err := s.client.List(ctx, list, client.InNamespace(db.Namespace)); err != nil {
		return nil, fmt.Errorf("database: list backups of %s: %w", db.Name, err)
	}
	var backups []Backup
	for i := range list.Items {
		if cluster, _, _ := unstructured.NestedString(list.Items[i].Object, "spec", "cluster", "name"); cluster == db.Name {
			backups = append(backups, backupFromObject(&list.Items[i]))
		}
	}
	sort.Slice(backups, func(i, j int) bool { return backups[i].Name < backups[j].Name })
	return backups, nil
}

func backupFromObject(o *unstructured.Unstructured) Backup {
	phase, _, _ := unstructured.NestedString(o.Object, "status", "phase")
	message, _, _ := unstructured.NestedString(o.Object, "status", "error")
	return Backup{
		Name:      o.GetName(),
		Phase:     phaseOfBackup(phase),
		Manual:    o.GetLabels()[LabelBackupTrigger] == backupTriggerManual,
		StartTime: nestedTime(o, "status", "startedAt"),
		StopTime:  nestedTime(o, "status", "stoppedAt"),
		Error:     message,
	}
}

func nestedTime(o *unstructured.Unstructured, fields ...string) *time.Time {
	raw, found, _ := unstructured.NestedString(o.Object, fields...)
	if !found || raw == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}
	return &t
}

// TriggerBackup starts a base backup now, besides the daily one. One backup runs at a time:
// a second request while one is unfinished is refused rather than queued, because two base
// backups of one cluster only compete for the same I/O.
func (s *Service) TriggerBackup(ctx context.Context, projectID, environmentID, databaseID string) (Backup, error) {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return Backup{}, err
	}
	switch {
	case db.DeletionTimestamp != nil:
		return Backup{}, ErrDatabaseDeleting
	case db.Spec.Suspended:
		return Backup{}, ErrDatabaseStopped
	}
	existing, err := s.databaseBackups(ctx, db)
	if err != nil {
		return Backup{}, err
	}
	for _, b := range existing {
		if b.Phase.inProgress() {
			return Backup{}, fmt.Errorf("%w: %s is still %s", ErrBackupInProgress, b.Name, "running")
		}
	}
	if err := s.requireBackupPlugin(ctx, db); err != nil {
		return Backup{}, err
	}
	backup := newManualBackup(db, s.now())
	if err := controllerutil.SetOwnerReference(db, backup, s.client.Scheme()); err != nil {
		return Backup{}, fmt.Errorf("database: own backup of %s: %w", db.Name, err)
	}
	if err := s.client.Create(ctx, backup); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return Backup{}, ErrBackupInProgress
		}
		return Backup{}, fmt.Errorf("database: trigger backup of %s: %w", db.Name, err)
	}
	return backupFromObject(backup), nil
}

// requireBackupPlugin refuses when the Database's Cluster does not declare the Barman Cloud
// plugin (or does not exist yet), because CNPG would accept the Backup and only then fail it.
func (s *Service) requireBackupPlugin(ctx context.Context, db *paasv1beta1.Database) error {
	cluster := &unstructured.Unstructured{}
	cluster.SetGroupVersionKind(ClusterGVK)
	if err := s.client.Get(ctx, client.ObjectKeyFromObject(db), cluster); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("%w: the cluster of %s is not created yet", ErrBackupNotConfigured, db.Name)
		}
		return fmt.Errorf("database: read cluster of %s: %w", db.Name, err)
	}
	plugins, _, err := unstructured.NestedSlice(cluster.Object, "spec", "plugins")
	if err != nil {
		return fmt.Errorf("database: read plugins of %s: %w", db.Name, err)
	}
	for _, p := range plugins {
		if m, ok := p.(map[string]any); ok && m["name"] == barmanPluginName {
			return nil
		}
	}
	return fmt.Errorf("%w: the cluster of %s has no %s plugin", ErrBackupNotConfigured, db.Name, barmanPluginName)
}

func newManualBackup(db *paasv1beta1.Database, now time.Time) *unstructured.Unstructured {
	b := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"cluster":             map[string]any{"name": db.Name},
		"method":              "plugin",
		"pluginConfiguration": map[string]any{"name": barmanPluginName},
	}}}
	b.SetGroupVersionKind(BackupGVK)
	b.SetName(db.Name + "-manual-" + now.UTC().Format(manualBackupTimeLayout))
	b.SetNamespace(db.Namespace)
	b.SetLabels(map[string]string{
		paasv1beta1.LabelProjectID:     db.Labels[paasv1beta1.LabelProjectID],
		paasv1beta1.LabelEnvironmentID: db.Labels[paasv1beta1.LabelEnvironmentID],
		paasv1beta1.LabelDatabaseID:    db.Name,
		LabelBackupTrigger:             backupTriggerManual,
	})
	return b
}

// ListRestorePoints reports the window the Orchestrator copied from the CNPG Cluster's status.
func (s *Service) ListRestorePoints(ctx context.Context, projectID, environmentID, databaseID string) (RestorePoints, error) {
	db, err := s.GetDatabase(ctx, projectID, environmentID, databaseID)
	if err != nil {
		return RestorePoints{}, err
	}
	return RestorePoints{
		EarliestRecoveryPoint: metaTime(db.Status.EarliestRecoveryPoint),
		LastSuccessfulBackup:  metaTime(db.Status.LastSuccessfulBackup),
	}, nil
}

func metaTime(t *metav1.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	v := t.Time
	return &v
}

// prepareRestore checks that a Database can be seeded from the source named in in, and returns
// in with the major version filled in. The source has to be a Database of the same Project that
// has taken a backup. A physical backup only restores into the same major version, and into a
// volume at least as large as the data was held in. The source may be deleting: a restore after
// a mistaken delete is the point of keeping its backups (ADR-0118).
func (s *Service) prepareRestore(ctx context.Context, in CreateInput) (CreateInput, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return in, err
	}
	restore := in.RestoreFrom
	if err := validateDatabaseID(restore.DatabaseID); err != nil {
		return in, invalidArgument("restore_from.database_id is malformed")
	}
	source, err := s.restoreSource(ctx, in.ProjectID, restore.DatabaseID)
	if err != nil {
		return in, err
	}
	if source.earliest == nil {
		return in, ErrNoRecoveryPoint
	}
	switch {
	case in.Version == "":
		in.Version = source.version
	case in.Version != source.version:
		return in, invalidArgument("version must be %s, the version of the Database being restored", source.version)
	}
	if in.StorageGB < source.storageGB {
		return in, invalidArgument("storage_gb must be at least %d, the size of the Database being restored", source.storageGB)
	}
	if target := restore.TargetTime; target != nil {
		if target.Before(*source.earliest) {
			return in, invalidArgument("target_time is before the earliest recovery point %s", source.earliest.UTC().Format(time.RFC3339))
		}
		if target.After(s.now()) {
			return in, invalidArgument("target_time is in the future")
		}
	}
	// The backup carries them, so the new Database says so whether or not the caller did.
	in.Extensions = slices.Concat(in.Extensions, source.extensions)
	return in, nil
}

// restoreSourceInfo is what a restore is checked against, from a Database or its tombstone.
type restoreSourceInfo struct {
	version    string
	storageGB  int32
	extensions []string
	// earliest is the oldest point the backups reach; nil when there is no backup yet.
	earliest *time.Time
}

// restoreSource finds the Project's own Database, or else the tombstone it left within the
// grace period (ADR-0118). One that does not exist, has expired, or belongs to another Project
// is the same answer, so ids do not leak.
func (s *Service) restoreSource(ctx context.Context, projectID, databaseID string) (restoreSourceInfo, error) {
	databases, err := s.projectDatabases(ctx, projectID)
	if err != nil {
		return restoreSourceInfo{}, err
	}
	for i := range databases {
		if databases[i].Name == databaseID {
			db := &databases[i]
			return restoreSourceInfo{version: db.Spec.Version, storageGB: db.Spec.StorageGB, extensions: extensionNames(db.Spec.Extensions), earliest: metaTime(db.Status.EarliestRecoveryPoint)}, nil
		}
	}
	info, found, err := s.deletedDatabase(ctx, projectID, databaseID)
	if err != nil {
		return restoreSourceInfo{}, err
	}
	if !found {
		return restoreSourceInfo{}, invalidArgument("restore_from.database_id %s is not a database of this project", databaseID)
	}
	return restoreSourceInfo{version: info.Version, storageGB: info.StorageGB, extensions: info.Extensions, earliest: &info.EarliestRecoveryPoint}, nil
}

// deletedDatabase reads the tombstone of a deleted Database of the Project. An expired or
// unreadable tombstone counts as none: a restore checked against a record that cannot be
// trusted is refused rather than guessed at.
func (s *Service) deletedDatabase(ctx context.Context, projectID, databaseID string) (databasetombstone.Info, bool, error) {
	var list corev1.ConfigMapList
	err := s.client.List(ctx, &list, client.MatchingLabels{
		databasetombstone.Label:     "true",
		paasv1beta1.LabelProjectID:  projectID,
		paasv1beta1.LabelDatabaseID: databaseID,
	})
	if err != nil {
		return databasetombstone.Info{}, false, fmt.Errorf("database: list tombstones: %w", err)
	}
	for i := range list.Items {
		info, err := databasetombstone.Parse(&list.Items[i])
		if err != nil || info.Expired(s.now()) {
			continue
		}
		return info, true, nil
	}
	return databasetombstone.Info{}, false, nil
}

// restoreSpec is the spec field a validated restore request becomes.
func restoreSpec(restore *RestoreInput) *paasv1beta1.DatabaseRestoreSource {
	out := &paasv1beta1.DatabaseRestoreSource{DatabaseID: restore.DatabaseID}
	if restore.TargetTime != nil {
		t := metav1.NewTime(restore.TargetTime.UTC())
		out.TargetTime = &t
	}
	return out
}
