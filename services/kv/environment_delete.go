package kv

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
)

// DeleteEnvironmentKVStores settles the KVStores of an Environment that is being deleted
// (Project Service's OnEnvironmentDeleted, ADR-0068). The Namespace deletion that follows removes
// them without going through DeleteKVStore, so this does what DeleteKVStore does for them:
// delete each and return its quota units. KVStore has no deletion protection and keeps no
// tombstone, so nothing can refuse it.
//
// It is idempotent. A KVStore already being deleted was handled by an earlier attempt, so its
// units are not returned a second time. An Environment without a CRD has nothing to delete.
func (s *Service) DeleteEnvironmentKVStores(ctx context.Context, projectID, environmentID string) error {
	if projectID == "" || environmentID == "" {
		return invalidArgument("project_id and environment_id must not be empty")
	}
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	switch {
	case errors.Is(err, envensure.ErrCRDMissing):
		return nil
	case err != nil:
		return err
	}
	var list paasv1beta1.KVStoreList
	if err := s.client.List(ctx, &list, client.InNamespace(paasv1beta1.NamespaceName(environmentID))); err != nil {
		return fmt.Errorf("kv: list kvstores of environment %s: %w", environmentID, err)
	}
	for i := range list.Items {
		kv := &list.Items[i]
		if kv.DeletionTimestamp != nil {
			continue
		}
		err := s.client.Delete(ctx, kv)
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("kv: delete kvstore %s: %w", kv.Name, err)
		}
		if err == nil { // NotFound: whoever removed it returned the units
			s.returnUnits(ctx, projectID, QuotaUnits(kv.Spec))
		}
	}
	return nil
}
