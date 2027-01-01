package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
)

// DeleteEnvironmentDatabases settles the Databases of an Environment that is being deleted
// (Project Service's OnEnvironmentDeleted, ADR-0068). The Namespace deletion that follows
// removes the Databases without going through DeleteDatabase, so this does what DeleteDatabase
// does for them: refuse while any has deletion protection, return the quota units, and schedule
// the backups for removal. Like a Project deletion, an Environment deletion has no grace period,
// so each Database is marked to leave no tombstone (which could not be written inside a
// terminating Namespace anyway).
//
// It is idempotent. A Database already being deleted was handled by an earlier attempt, so its
// units are not returned a second time. An Environment without a CRD has nothing to delete.
func (s *Service) DeleteEnvironmentDatabases(ctx context.Context, projectID, environmentID string) error {
	if err := validateScope(projectID, environmentID); err != nil {
		return err
	}
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	switch {
	case errors.Is(err, envensure.ErrCRDMissing):
		return nil
	case err != nil:
		return err
	}
	var list paasv1beta1.DatabaseList
	if err := s.client.List(ctx, &list, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return fmt.Errorf("database: list databases of environment %s: %w", environmentID, err)
	}
	// All or nothing: a protected Database refuses the whole deletion, so the unprotected ones
	// beside it are not deleted first.
	var protected []string
	for i := range list.Items {
		if db := &list.Items[i]; db.DeletionTimestamp == nil && db.Spec.DeletionProtection {
			protected = append(protected, db.Name)
		}
	}
	if len(protected) > 0 {
		return fmt.Errorf("%w: %s; remove the protection first",
			ErrEnvironmentHasProtectedDatabase, strings.Join(protected, ", "))
	}
	for i := range list.Items {
		if db := &list.Items[i]; db.DeletionTimestamp == nil {
			if err := s.deleteWithoutTombstone(ctx, projectID, db); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) deleteWithoutTombstone(ctx context.Context, projectID string, db *paasv1beta1.Database) error {
	if db.Annotations[paasv1beta1.AnnotationSkipTombstone] != "true" {
		patch := client.MergeFrom(db.DeepCopy())
		if db.Annotations == nil {
			db.Annotations = map[string]string{}
		}
		db.Annotations[paasv1beta1.AnnotationSkipTombstone] = "true"
		if err := s.client.Patch(ctx, db, patch); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("database: mark database %s for deletion without tombstone: %w", db.Name, err)
		}
	}
	err := s.client.Delete(ctx, db)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("database: delete database %s: %w", db.Name, err)
	}
	if err != nil {
		return nil // already gone: whoever removed it returned the units
	}
	s.returnUnits(ctx, projectID, QuotaUnits(db.Spec))
	// After the delete, never before, and best effort like DeleteDatabase: the Database is gone
	// either way.
	if s.backups != nil {
		if err := s.backups.ExpireDatabase(context.WithoutCancel(ctx), projectID, db.Name); err != nil {
			slog.ErrorContext(ctx, "database: schedule backup removal of a database deleted with its environment (its backups stay until removed by hand)", "project_id", projectID, "database_id", db.Name, "error", err)
		}
	}
	return nil
}
