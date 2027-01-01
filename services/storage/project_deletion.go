package storage

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// PurgeProjectBuckets requests deletion of every Bucket in the project's
// storage Namespace, skipping the soft-delete grace period (it already
// elapsed on the Project side, ADR-0074), and returns how many still exist.
// Those are held by the paas.dev/bucket-purge finalizer until storage-controller
// has removed their SeaweedFS buckets, so the caller keeps polling until the
// count reaches zero. It is idempotent.
//
// Once no Bucket remains the project's storage Namespace is deleted too, and
// it counts as one remaining object until it is really gone, so the cascade
// does not report DONE while the Namespace is still Terminating (ADR-0074).
// A Namespace labelled for another project is never touched.
func (s *Service) PurgeProjectBuckets(ctx context.Context, projectID string) (int, error) {
	if err := validateProjectID(projectID); err != nil {
		return 0, err
	}
	ns := client.InNamespace(NamespaceName(projectID))
	var list paasv1beta1.BucketList
	if err := s.client.List(ctx, &list, ns); err != nil {
		return 0, fmt.Errorf("storage: purge project buckets: list: %w", err)
	}
	for i := range list.Items {
		b := &list.Items[i]
		if b.DeletionTimestamp != nil {
			continue
		}
		if err := s.client.Delete(ctx, b); client.IgnoreNotFound(err) != nil {
			return 0, fmt.Errorf("storage: purge project buckets: delete %s: %w", b.Name, err)
		}
	}
	if err := s.client.List(ctx, &list, ns); err != nil {
		return 0, fmt.Errorf("storage: purge project buckets: recount: %w", err)
	}
	if len(list.Items) > 0 {
		return len(list.Items), nil
	}
	return s.deleteStorageNamespace(ctx, projectID)
}

// deleteStorageNamespace requests deletion of the project's storage Namespace
// and returns 1 while it still exists, 0 once it is gone.
func (s *Service) deleteStorageNamespace(ctx context.Context, projectID string) (int, error) {
	var ns corev1.Namespace
	err := s.client.Get(ctx, types.NamespacedName{Name: NamespaceName(projectID)}, &ns)
	if apierrors.IsNotFound(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("storage: purge project buckets: get namespace: %w", err)
	}
	if ns.Labels[paasv1beta1.LabelProjectID] != projectID {
		return 0, nil
	}
	if ns.DeletionTimestamp == nil {
		if err := s.client.Delete(ctx, &ns); client.IgnoreNotFound(err) != nil {
			return 0, fmt.Errorf("storage: purge project buckets: delete namespace: %w", err)
		}
	}
	err = s.client.Get(ctx, types.NamespacedName{Name: ns.Name}, &ns)
	if apierrors.IsNotFound(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("storage: purge project buckets: recheck namespace: %w", err)
	}
	return 1, nil
}
