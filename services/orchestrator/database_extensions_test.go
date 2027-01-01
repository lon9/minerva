package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func withVector(d *paasv1beta1.Database) {
	d.Spec.Extensions = []paasv1beta1.DatabaseExtension{paasv1beta1.DatabaseExtensionVector}
}

// contents is CNPG's Database for the harness's Database, or nil.
func (h *dbHarness) contents() *unstructured.Unstructured {
	h.t.Helper()
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(DatabaseContentsGVK)
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: dbName}, o)
	if apierrors.IsNotFound(err) {
		return nil
	}
	require.NoError(h.t, err)
	return o
}

// contentsReport plays CNPG's instance manager.
func (h *dbHarness) contentsReport(status map[string]any) {
	h.t.Helper()
	o := h.contents()
	require.NotNil(h.t, o)
	require.NoError(h.t, unstructured.SetNestedMap(o.Object, status, "status"))
	require.NoError(h.t, h.c.Update(context.Background(), o))
}

func TestDatabaseReconciler_createsNoDatabaseContentsWithoutExtensions(t *testing.T) {
	h := newDBHarness(t, testDatabase(nil))

	h.reconcile()

	require.Nil(t, h.contents())
}

func TestDatabaseReconciler_asksCNPGForTheExtensionsAndKeepsTheData(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(withVector))

	// Act
	h.reconcile()

	// Assert
	o := h.contents()
	require.NotNil(t, o)
	require.Equal(t, map[string]any{
		"name": "app", "owner": "app", "ensure": "present", "databaseReclaimPolicy": "retain",
		"cluster":    map[string]any{"name": dbName},
		"extensions": []any{map[string]any{"name": "vector", "ensure": "present"}},
	}, o.Object["spec"])
	require.Equal(t, dbName, o.GetOwnerReferences()[0].Name)
	require.Equal(t, "e1", o.GetLabels()[paasv1beta1.LabelEnvironmentID])
}

func TestDatabaseReconciler_isReadyOnlyOnceTheExtensionsAreThere(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(withVector))
	h.reconcile()
	h.cnpgReports(healthy(1))

	// Act & Assert: CNPG has not looked at it yet
	h.reconcile()
	require.Equal(t, paasv1beta1.DatabasePhaseProvisioning, h.database().Status.Phase)
	require.Equal(t, "EnablingExtensions", h.ready().Reason)

	// Act & Assert: it failed, and the reason is shown
	// CNPG leaves observedGeneration alone when it fails (SetAsFailed), so it is behind here.
	o := h.contents()
	o.SetGeneration(1)
	require.NoError(t, h.c.Update(context.Background(), o))
	h.contentsReport(map[string]any{"applied": false, "message": "extension boom"})
	h.reconcile()
	require.Equal(t, metav1.ConditionFalse, h.ready().Status)
	require.Contains(t, h.ready().Message, "extension boom")

	// Act & Assert
	h.contentsReport(map[string]any{"applied": true, "observedGeneration": int64(1)})
	h.reconcile()
	require.Equal(t, paasv1beta1.DatabasePhaseReady, h.database().Status.Phase)
}

func TestDatabaseReconciler_addingAnExtensionToAReadyDatabaseIsAnUpdate(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.reconcile()
	require.Equal(t, paasv1beta1.DatabasePhaseReady, h.database().Status.Phase)

	// Act
	h.update(withVector)
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseUpdating, h.database().Status.Phase)
	require.NotNil(t, h.contents())
}

func TestDatabaseReconciler_anAnswerForAnOlderSpecDoesNotCount(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(withVector))
	h.reconcile()
	h.cnpgReports(healthy(1))
	o := h.contents()
	o.SetGeneration(2)
	require.NoError(t, h.c.Update(context.Background(), o))
	h.contentsReport(map[string]any{"applied": true, "observedGeneration": int64(1)})

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, "EnablingExtensions", h.ready().Reason)
}

func TestDatabaseReconciler_aStoppedDatabaseDoesNotWaitForExtensions(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(func(d *paasv1beta1.Database) { withVector(d); d.Spec.Suspended = true }))
	h.reconcile()
	h.cnpgReports(hibernated())

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseStopped, h.database().Status.Phase)
}
