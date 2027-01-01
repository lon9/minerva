package build

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	reasonLogsArchived      = "Archived"
	reasonLogsArchiveFailed = "ArchiveFailed"

	// logArchiveRetryInterval is how long a failed archive waits before the next
	// attempt. The Pod outlives the Build's TTL wait, so retrying costs nothing
	// but time.
	logArchiveRetryInterval = 30 * time.Second
)

// PodLogReader returns the combined log of every container of a Pod.
type PodLogReader interface {
	PodLogs(ctx context.Context, namespace, pod string) ([]byte, error)
}

// LogStore is the system log bucket (ADR-0092). Put returns the reference to
// record in Build.status.logsRef; Delete must treat a missing object as success.
type LogStore interface {
	Put(ctx context.Context, key string, data []byte) (ref string, err error)
	Delete(ctx context.Context, key string) error
}

// LogReader fetches an archived log by object key; a missing object is
// ErrLogNotFound. LogStore implementations that can also read satisfy it.
type LogReader interface {
	Get(ctx context.Context, key string) ([]byte, error)
}

func (r *BuildReconciler) logStoreEnabled() bool { return r.PodLogs != nil && r.LogStore != nil }

// logObjectKey is derived from the Build alone so cleanup can delete the object
// even when logsRef was never recorded. The UID keeps a re-created Build of the
// same name from sharing, or deleting, its predecessor's log.
func logObjectKey(b *paasv1beta1.Build) string {
	return fmt.Sprintf("%s/%s-%s.log", b.Namespace, b.Name, b.UID)
}

// archiveLogs copies a finished Build's Pod log to the log bucket and records
// logsRef. A failure never changes the Build's outcome: it is recorded as a
// False LogsArchived condition and retried. A Build without a Pod (existing
// image, or the Pod was deleted) has nothing to archive.
func (r *BuildReconciler) archiveLogs(ctx context.Context, b *paasv1beta1.Build) (ctrl.Result, error) {
	if !r.logStoreEnabled() || !ownsPushedTag(b) || b.Status.LogsRef != "" {
		return ctrl.Result{}, nil
	}
	var pod corev1.Pod
	switch err := r.Get(ctx, client.ObjectKeyFromObject(b), &pod); {
	case apierrors.IsNotFound(err):
		return ctrl.Result{}, nil
	case err != nil:
		return ctrl.Result{}, err
	}
	ref, err := r.putPodLogs(ctx, b)
	if err != nil {
		return ctrl.Result{RequeueAfter: logArchiveRetryInterval},
			r.setLogsCondition(ctx, b, metav1.ConditionFalse, reasonLogsArchiveFailed, err.Error(), "")
	}
	return ctrl.Result{}, r.setLogsCondition(ctx, b, metav1.ConditionTrue, reasonLogsArchived, "build log archived", ref)
}

func (r *BuildReconciler) putPodLogs(ctx context.Context, b *paasv1beta1.Build) (string, error) {
	data, err := r.PodLogs.PodLogs(ctx, b.Namespace, b.Name)
	if err != nil {
		return "", fmt.Errorf("read pod log: %w", err)
	}
	ref, err := r.LogStore.Put(ctx, logObjectKey(b), data)
	if err != nil {
		return "", fmt.Errorf("store log: %w", err)
	}
	return ref, nil
}

// setLogsCondition records the archive outcome, skipping an unchanged write.
func (r *BuildReconciler) setLogsCondition(ctx context.Context, b *paasv1beta1.Build, status metav1.ConditionStatus, reason, message, logsRef string) error {
	if existing := apimeta.FindStatusCondition(b.Status.Conditions, paasv1beta1.ConditionBuildLogsArchived); existing != nil &&
		existing.Status == status && existing.Reason == reason && existing.Message == message && b.Status.LogsRef == logsRef {
		return nil
	}
	updated := b.DeepCopy()
	if logsRef != "" {
		updated.Status.LogsRef = logsRef
	}
	apimeta.SetStatusCondition(&updated.Status.Conditions, metav1.Condition{
		Type:               paasv1beta1.ConditionBuildLogsArchived,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: b.Generation,
	})
	return r.Status().Update(ctx, updated)
}
