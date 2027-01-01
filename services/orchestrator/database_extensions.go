package orchestrator

import (
	"context"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const reasonEnablingExtensions = "EnablingExtensions"

// buildDatabaseContents asks CNPG, whose instance manager is superuser, to create the
// extensions the owner may not. Deleting it never drops the data: the volumes go with the Cluster.
func buildDatabaseContents(db *paasv1beta1.Database) *unstructured.Unstructured {
	extensions := make([]any, 0, len(db.Spec.Extensions))
	for _, e := range db.Spec.Extensions {
		extensions = append(extensions, map[string]any{"name": string(e), "ensure": "present"})
	}
	o := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"name":                  databaseOwnerRole,
		"owner":                 databaseOwnerRole,
		"ensure":                "present",
		"databaseReclaimPolicy": "retain",
		"cluster":               map[string]any{"name": db.Name},
		"extensions":            extensions,
	}}}
	o.SetGroupVersionKind(DatabaseContentsGVK)
	o.SetName(db.Name)
	o.SetNamespace(db.Namespace)
	o.SetLabels(databaseLabels(db))
	return o
}

// ensureExtensions writes CNPG's Database and returns it as it stands; nil when db has no
// extensions. They can only be added, so there is never one to remove.
func (r *DatabaseReconciler) ensureExtensions(ctx context.Context, db *paasv1beta1.Database) (*unstructured.Unstructured, error) {
	if len(db.Spec.Extensions) == 0 {
		return nil, nil
	}
	desired := buildDatabaseContents(db)
	if err := controllerutil.SetControllerReference(db, desired, r.Scheme()); err != nil {
		return nil, err
	}
	err := ensureObject(ctx, r.Client, desired, desiredHash(desired.Object["spec"]), func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
	})
	if err != nil {
		return nil, err
	}
	current := &unstructured.Unstructured{}
	current.SetGroupVersionKind(DatabaseContentsGVK)
	if err := r.Get(ctx, client.ObjectKeyFromObject(db), current); err != nil {
		// The cache may not have what was just created; its event brings the reconciler back.
		return desired, client.IgnoreNotFound(err)
	}
	return current, nil
}

// withExtensions holds back Ready until CNPG has applied the extensions. contents is nil when
// the Database has none.
func withExtensions(db *paasv1beta1.Database, contents *unstructured.Unstructured, obs databaseObservation) databaseObservation {
	if contents == nil || obs.Phase != paasv1beta1.DatabasePhaseReady {
		return obs
	}
	applied, _, _ := unstructured.NestedBool(contents.Object, "status", "applied")
	current := nestedCount(contents, "status", "observedGeneration") == contents.GetGeneration()
	if applied && current {
		return obs
	}
	obs.Phase, obs.Reason, obs.Message = paasv1beta1.DatabasePhaseUpdating, reasonEnablingExtensions, "waiting for the extensions to be created"
	if db.Status.Phase == "" || db.Status.Phase == paasv1beta1.DatabasePhaseProvisioning {
		obs.Phase = paasv1beta1.DatabasePhaseProvisioning
	}
	// CNPG does not move observedGeneration when it fails, so the message counts without it.
	if message, _, _ := unstructured.NestedString(contents.Object, "status", "message"); message != "" {
		obs.Message = "the extensions could not be created: " + message
	}
	return obs
}
