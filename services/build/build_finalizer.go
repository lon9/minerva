package build

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// CleanupFinalizer holds a Build until the tag it pushed is removed (ADR-0083).
	CleanupFinalizer = "paas.dev/build-cleanup"

	// DefaultCleanupTimeout is how long cleanup may keep failing before the
	// finalizer is dropped and the leak is counted (ADR-0083).
	DefaultCleanupTimeout = 5 * time.Minute
)

// TagDeleter removes one tag from the platform registry (registry-admin's
// DeleteTag). It must be idempotent: a tag that is already gone is not an error.
type TagDeleter interface {
	DeleteTag(ctx context.Context, projectID, repository, tag string) error
}

// pushTag is the tag the push container writes; only this tag is ever deleted.
func pushTag(buildName string) string { return "build-" + buildName }

// ownsPushedTag reports whether the Build pushed a tag of its own. An
// existing-image Build only points at someone else's image.
func ownsPushedTag(b *paasv1beta1.Build) bool {
	return b.Spec.Source.Type != paasv1beta1.BuildSourceImage
}

func (r *BuildReconciler) cleanupEnabled() bool { return r.TagDeleter != nil || r.logStoreEnabled() }

func (r *BuildReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *BuildReconciler) cleanupTimeout() time.Duration {
	if r.CleanupTimeout > 0 {
		return r.CleanupTimeout
	}
	return DefaultCleanupTimeout
}

// ensureCleanupFinalizer adds the finalizer to a Build that will push a tag.
func (r *BuildReconciler) ensureCleanupFinalizer(ctx context.Context, b *paasv1beta1.Build) error {
	if !r.cleanupEnabled() || !ownsPushedTag(b) || controllerutil.ContainsFinalizer(b, CleanupFinalizer) {
		return nil
	}
	controllerutil.AddFinalizer(b, CleanupFinalizer)
	return r.Update(ctx, b)
}

// finalize deletes the pushed tag, then releases the Build. If cleanup keeps
// failing past the timeout the Build is released anyway and the leak counted:
// a stuck Terminating Namespace is worse than an orphaned tag (ADR-0083).
func (r *BuildReconciler) finalize(ctx context.Context, b *paasv1beta1.Build) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(b, CleanupFinalizer) {
		return ctrl.Result{}, nil
	}
	if !r.cleanupEnabled() || !ownsPushedTag(b) {
		return ctrl.Result{}, r.releaseFinalizer(ctx, b)
	}
	err := r.cleanupArtifacts(ctx, b)
	if err == nil {
		return ctrl.Result{}, r.releaseFinalizer(ctx, b)
	}
	if r.now().Sub(b.DeletionTimestamp.Time) < r.cleanupTimeout() {
		return ctrl.Result{}, fmt.Errorf("build cleanup: %w", err)
	}
	slog.Warn("build cleanup timed out, releasing finalizer with leaked artifacts",
		"build", client.ObjectKeyFromObject(b).String(), "tag", pushTag(b.Name), "error", err)
	if r.OnCleanupLeaked != nil {
		r.OnCleanupLeaked()
	}
	return ctrl.Result{}, r.releaseFinalizer(ctx, b)
}

// cleanupArtifacts removes what the Build left behind: the pushed tag and the
// archived log. Both are attempted so one failing does not hide the other.
func (r *BuildReconciler) cleanupArtifacts(ctx context.Context, b *paasv1beta1.Build) error {
	var errs []error
	if r.TagDeleter != nil {
		if err := r.TagDeleter.DeleteTag(ctx, b.Labels[paasv1beta1.LabelProjectID], b.Spec.Destination.Repository, pushTag(b.Name)); err != nil {
			errs = append(errs, fmt.Errorf("delete tag: %w", err))
		}
	}
	if r.logStoreEnabled() {
		// By key, not logsRef: an object written just before the status update
		// failed has no logsRef yet. Deleting a missing object is a success.
		if err := r.LogStore.Delete(ctx, logObjectKey(b)); err != nil {
			errs = append(errs, fmt.Errorf("delete log: %w", err))
		}
	}
	return errors.Join(errs...)
}

func (r *BuildReconciler) releaseFinalizer(ctx context.Context, b *paasv1beta1.Build) error {
	controllerutil.RemoveFinalizer(b, CleanupFinalizer)
	return client.IgnoreNotFound(r.Update(ctx, b))
}
