package orchestrator

import (
	"context"
	"encoding/json"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	eventDatabaseProvisioned  = "database.provisioned"
	eventDatabaseFailed       = "database.failed"
	eventDatabaseBackupFailed = "database.backup_failed"
	eventDatabaseForceStopped = "database.force_stopped"
)

// notify records a project-scoped event for the transitions a Project's people want to hear
// about: the first Ready, the Cluster giving up, and backups falling behind. before is the
// status prior to the write that carries obs, so a steady state raises nothing.
func (r *DatabaseReconciler) notify(ctx context.Context, db *paasv1beta1.Database, before paasv1beta1.DatabaseStatus, obs databaseObservation) {
	var eventType string
	var severity platformevents.Severity
	reason, message := obs.Reason, obs.Message
	switch {
	case obs.Phase == paasv1beta1.DatabasePhaseReady && (before.Phase == "" || before.Phase == paasv1beta1.DatabasePhaseProvisioning):
		eventType, severity = eventDatabaseProvisioned, platformevents.SeverityInfo
	case obs.Phase == paasv1beta1.DatabasePhaseFailed && before.Phase != paasv1beta1.DatabasePhaseFailed:
		eventType, severity = eventDatabaseFailed, platformevents.SeverityError
	case backupBecameUnhealthy(before, obs):
		eventType, severity = eventDatabaseBackupFailed, platformevents.SeverityWarning
		reason, message = obs.BackupHealth.Reason, obs.BackupHealth.Message
	case forceStopCompleted(db, before, obs):
		eventType, severity = eventDatabaseForceStopped, platformevents.SeverityWarning
		reason, message = obs.Reason, "an Operator stopped this database: "+db.Annotations[paasv1beta1.AnnotationForceStopReason]
	default:
		return
	}
	payload, err := json.Marshal(map[string]string{
		"database_id": db.Name, "name": db.Spec.Name, "display_name": db.Spec.DisplayName, "environment_id": db.Labels[paasv1beta1.LabelEnvironmentID],
		"reason": reason, "message": truncate(message, maxNotificationMessageBytes),
	})
	if err != nil {
		return
	}
	r.notifier().Record(ctx, platformevents.Event{
		EventType: eventType,
		Scope:     platformevents.ScopeProject,
		Severity:  severity,
		ProjectID: db.Labels[paasv1beta1.LabelProjectID],
		Payload:   string(payload),
	})
}

// backupBecameUnhealthy is true on the write that first flips BackupHealthy to False.
func backupBecameUnhealthy(before paasv1beta1.DatabaseStatus, obs databaseObservation) bool {
	if obs.BackupHealth == nil || obs.BackupHealth.Healthy {
		return false
	}
	prev := apimeta.FindStatusCondition(before.Conditions, paasv1beta1.ConditionDatabaseBackupHealthy)
	return prev == nil || prev.Status != metav1.ConditionFalse
}

// forceStopCompleted is true on the write that first reports Stopped for a Database an Operator
// stopped; an owner's own stop carries no reason annotation and raises nothing.
func forceStopCompleted(db *paasv1beta1.Database, before paasv1beta1.DatabaseStatus, obs databaseObservation) bool {
	return obs.Phase == paasv1beta1.DatabasePhaseStopped && before.Phase != paasv1beta1.DatabasePhaseStopped &&
		db.Annotations[paasv1beta1.AnnotationForceStopReason] != ""
}
