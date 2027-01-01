// Package databasetombstone is the record a deleted Database leaves behind so it can still be
// restored for a week (ADR-0118 Decision 5). The Database object is gone once its finalizer
// lets go, and with it the version, size and recovery window a restore is checked against; the
// Orchestrator writes them here as it deletes, and database-admin reads them in place of the
// Database. It is a ConfigMap in the Environment Namespace, so deleting the Environment (or
// the Project, which cascades to it) takes the grace period with it.
package databasetombstone

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// Label marks a ConfigMap as a tombstone, so they can be listed without reading every ConfigMap.
	Label = "paas.dev/database-tombstone"

	// Retention is how long after a delete the Database can still be restored. It matches the
	// Barman retention policy the backups are kept under.
	Retention = 7 * 24 * time.Hour

	keyVersion      = "version"
	keyStorageGB    = "storageGB"
	keyExtensions   = "extensions"
	keyEarliest     = "earliestRecoveryPoint"
	keyDeletedAt    = "deletedAt"
	nameSuffix      = "-deleted"
	timestampLayout = time.RFC3339
)

// Info is what a restore needs from the Database that was deleted.
type Info struct {
	DatabaseID string
	ProjectID  string
	Version    string
	StorageGB  int32
	// Extensions are the ones the platform enabled, which the backups contain.
	Extensions []string
	// EarliestRecoveryPoint is the oldest point the backups reached when the Database was deleted.
	EarliestRecoveryPoint time.Time
	DeletedAt             time.Time
}

// Expired reports whether the grace period is over at now.
func (i Info) Expired(now time.Time) bool {
	return !now.Before(i.DeletedAt.Add(Retention))
}

// Name is the ConfigMap name for a Database id.
func Name(databaseID string) string { return databaseID + nameSuffix }

// New builds the tombstone of db, deleted at deletedAt. ok is false when db never completed a
// backup: it has nothing to restore from, so it leaves no tombstone.
func New(db *paasv1beta1.Database, deletedAt time.Time) (*corev1.ConfigMap, bool) {
	if db.Status.EarliestRecoveryPoint == nil || db.Status.EarliestRecoveryPoint.IsZero() {
		return nil, false
	}
	extensions := make([]string, 0, len(db.Spec.Extensions))
	for _, e := range db.Spec.Extensions {
		extensions = append(extensions, string(e))
	}
	return &corev1.ConfigMap{
		Name:      Name(db.Name),
		Namespace: db.Namespace,
		Labels: map[string]string{
			Label:                       "true",
			paasv1beta1.LabelProjectID:  db.Labels[paasv1beta1.LabelProjectID],
			paasv1beta1.LabelDatabaseID: db.Name,
		},
		Data: map[string]string{
			keyVersion:    db.Spec.Version,
			keyStorageGB:  strconv.Itoa(int(db.Spec.StorageGB)),
			keyExtensions: strings.Join(extensions, ","),
			keyEarliest:   db.Status.EarliestRecoveryPoint.UTC().Format(timestampLayout),
			keyDeletedAt:  deletedAt.UTC().Format(timestampLayout),
		},
	}, true
}

// Parse reads a tombstone ConfigMap back. A ConfigMap missing any field is an error, not a
// partial tombstone: a restore checked against guesses could go wrong.
func Parse(cm *corev1.ConfigMap) (Info, error) {
	info := Info{
		DatabaseID: cm.Labels[paasv1beta1.LabelDatabaseID],
		ProjectID:  cm.Labels[paasv1beta1.LabelProjectID],
		Version:    cm.Data[keyVersion],
	}
	if info.DatabaseID == "" || info.ProjectID == "" || info.Version == "" {
		return Info{}, fmt.Errorf("databasetombstone: %s/%s is missing its ids or version", cm.Namespace, cm.Name)
	}
	storage, err := strconv.ParseInt(cm.Data[keyStorageGB], 10, 32)
	if err != nil {
		return Info{}, fmt.Errorf("databasetombstone: %s/%s storageGB: %w", cm.Namespace, cm.Name, err)
	}
	info.StorageGB = int32(storage)
	if names := cm.Data[keyExtensions]; names != "" {
		info.Extensions = strings.Split(names, ",")
	}
	if info.EarliestRecoveryPoint, err = time.Parse(timestampLayout, cm.Data[keyEarliest]); err != nil {
		return Info{}, fmt.Errorf("databasetombstone: %s/%s earliestRecoveryPoint: %w", cm.Namespace, cm.Name, err)
	}
	if info.DeletedAt, err = time.Parse(timestampLayout, cm.Data[keyDeletedAt]); err != nil {
		return Info{}, fmt.Errorf("databasetombstone: %s/%s deletedAt: %w", cm.Namespace, cm.Name, err)
	}
	return info, nil
}
