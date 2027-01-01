package database

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// ProjectDatabaseDeleter removes every Database of a Project in response to Project Service's
// OnProjectDeleted cascade (ADR-0074). Deletion protection is ignored: it guards a tenant's
// DeleteDatabase, and a Project being deleted takes everything with it.
type ProjectDatabaseDeleter struct {
	client client.Client
	// backups is nil unless backup cleanup is wired in (WithProjectBackupCleaner).
	backups projectBackupCleaner
}

// projectBackupCleaner is the part of *BackupCleaner the deleter needs.
type projectBackupCleaner interface {
	ExpireProject(ctx context.Context, projectID string) error
}

// WithProjectBackupCleaner makes the deleter schedule the Project's backups for removal once its
// Databases have been deleted on every cluster.
func WithProjectBackupCleaner(c projectBackupCleaner) ProjectDatabaseDeleterOption {
	return func(d *ProjectDatabaseDeleter) { d.backups = c }
}

// ProjectDatabaseDeleterOption customises a ProjectDatabaseDeleter.
type ProjectDatabaseDeleterOption func(*ProjectDatabaseDeleter)

func NewProjectDatabaseDeleter(c client.Client, opts ...ProjectDatabaseDeleterOption) *ProjectDatabaseDeleter {
	d := &ProjectDatabaseDeleter{client: c}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// DeleteProjectDatabases deletes the project's Databases on the cluster of ctx, which the caller
// chooses, and returns how many it found. Databases still terminating (the Orchestrator's finalizer is waiting for their
// volumes) count, so the caller keeps polling until a pass finds none. It is idempotent, and one
// failing Database fails the pass rather than reporting a partial cleanup as done.
func (d *ProjectDatabaseDeleter) DeleteProjectDatabases(ctx context.Context, projectID string) (int, error) {
	if projectID == "" {
		return 0, invalidArgument("project_id must not be empty")
	}
	found, err := d.deleteOnCluster(ctx, projectID)
	if err != nil {
		return 0, err
	}
	// Only once the cluster has accepted the deletes: the Project is going, so nothing under
	// its prefix is worth keeping, but a failed pass must not have started the clock.
	if d.backups != nil {
		if err := d.backups.ExpireProject(ctx, projectID); err != nil {
			return 0, err
		}
	}
	return found, nil
}

func (d *ProjectDatabaseDeleter) deleteOnCluster(ctx context.Context, projectID string) (int, error) {
	var list paasv1beta1.DatabaseList
	if err := d.client.List(ctx, &list, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return 0, fmt.Errorf("database: list databases: %w", err)
	}
	for i := range list.Items {
		db := &list.Items[i]
		if db.DeletionTimestamp != nil {
			continue
		}
		// Marked first: Project deletion has no grace period (ADR-0118), so the Orchestrator
		// must not leave a tombstone, which would also fail inside a terminating Namespace.
		if db.Annotations[paasv1beta1.AnnotationSkipTombstone] != "true" {
			patch := client.MergeFrom(db.DeepCopy())
			if db.Annotations == nil {
				db.Annotations = map[string]string{}
			}
			db.Annotations[paasv1beta1.AnnotationSkipTombstone] = "true"
			if err := d.client.Patch(ctx, db, patch); err != nil && !apierrors.IsNotFound(err) {
				return 0, fmt.Errorf("database: mark database %s for deletion without tombstone: %w", db.Name, err)
			}
		}
		if err := d.client.Delete(ctx, db); err != nil && !apierrors.IsNotFound(err) {
			return 0, fmt.Errorf("database: delete database %s: %w", db.Name, err)
		}
	}
	return len(list.Items), nil
}
