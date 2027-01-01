package orchestrator

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
)

func (h *dbHarness) eventTypes() []string {
	h.events.mu.Lock()
	defer h.events.mu.Unlock()
	types := make([]string, 0, len(h.events.events))
	for _, e := range h.events.events {
		types = append(types, e.EventType)
	}
	return types
}

func TestDatabaseReconciler_notifiesTheProjectOnceWhenProvisioningFinishes(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	require.Empty(t, h.eventTypes(), "still provisioning")
	h.cnpgReports(healthy(1))

	// Act
	h.reconcile()
	h.reconcile()

	// Assert
	require.Equal(t, []string{"database.provisioned"}, h.eventTypes())
	e := h.events.events[0]
	require.Equal(t, platformevents.ScopeProject, e.Scope)
	require.Equal(t, platformevents.SeverityInfo, e.Severity)
	require.Equal(t, "p1", e.ProjectID)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(e.Payload), &payload))
	require.Equal(t, dbName, payload["database_id"])
	require.Equal(t, "orders-db", payload["display_name"])
	require.Equal(t, "e1", payload["environment_id"], "the Console links to the Database through its Environment")
}

func TestDatabaseReconciler_staysQuietWhenARunningDatabaseIsUpdatedAndSettlesAgain(t *testing.T) {
	// Arrange: ready, then a rolling update, then ready again
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.reconcile()
	h.cnpgReports(map[string]any{"phase": "Waiting for the instances to become active", "readyInstances": int64(0), "instances": int64(1)})
	h.reconcile()
	require.Equal(t, paasv1beta1.DatabasePhaseUpdating, h.database().Status.Phase)

	// Act
	h.cnpgReports(healthy(1))
	h.reconcile()

	// Assert
	require.Equal(t, []string{"database.provisioned"}, h.eventTypes(), "only the first Ready is a provisioning event")
}

func TestDatabaseReconciler_notifiesTheProjectOnceWhenTheClusterIsUnrecoverable(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(map[string]any{"phase": cnpgPhaseUnrecoverable, "phaseReason": "the primary lost its volume"})

	// Act
	h.reconcile()
	h.reconcile()

	// Assert
	require.Equal(t, []string{"database.failed"}, h.eventTypes())
	e := h.events.events[0]
	require.Equal(t, platformevents.SeverityError, e.Severity)
	require.Contains(t, e.Payload, "the primary lost its volume")
}

func TestDatabaseReconciler_notifiesTheProjectOnceWhenBackupsGoStale(t *testing.T) {
	// Arrange: created two hours ago, so the first day without a backup is still fine
	h := newDBHarness(t, backedUpDatabase(2*time.Hour))
	h.cfg, h.now = backupConfig(), backupClock
	h.reconcile()
	h.lastBackupWas(time.Hour)
	h.reconcile()
	require.Equal(t, []string{"database.provisioned"}, h.eventTypes())

	// Act: the last backup is now older than 26 hours
	h.lastBackupWas(27 * time.Hour)
	h.reconcile()
	h.reconcile()

	// Assert
	require.Equal(t, []string{"database.provisioned", "database.backup_failed"}, h.eventTypes())
	e := h.events.events[1]
	require.Equal(t, platformevents.SeverityWarning, e.Severity)
	require.Contains(t, e.Payload, "BackupStale")
}

func TestDatabaseReconciler_notifiesTheProjectWithTheReasonWhenAnOperatorForceStopsIt(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.reconcile()
	h.update(func(d *paasv1beta1.Database) {
		d.Spec.Suspended = true
		d.Annotations = map[string]string{paasv1beta1.AnnotationForceStopReason: "abuse report #42"}
	})
	h.reconcile()
	h.cnpgReports(hibernated())

	// Act
	h.reconcile()
	h.reconcile()

	// Assert
	require.Equal(t, []string{"database.provisioned", "database.force_stopped"}, h.eventTypes())
	e := h.events.events[1]
	require.Equal(t, platformevents.ScopeProject, e.Scope)
	require.Equal(t, platformevents.SeverityWarning, e.Severity)
	require.Contains(t, e.Payload, "abuse report #42")
}

func TestDatabaseReconciler_staysQuietWhenTheOwnerStopsItThemselves(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.reconcile()
	h.update(func(d *paasv1beta1.Database) { d.Spec.Suspended = true })
	h.reconcile()
	h.cnpgReports(hibernated())

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, []string{"database.provisioned"}, h.eventTypes())
}
