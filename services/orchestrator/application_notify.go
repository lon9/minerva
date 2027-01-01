package orchestrator

import (
	"context"
	"encoding/json"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	eventRolloutSucceeded = "release.rollout_succeeded"
	eventRolloutFailed    = "release.rollout_failed"

	// maxNotificationMessageBytes bounds the free-text message copied into an
	// event, which platformevents drops rather than resends when oversized.
	maxNotificationMessageBytes = 512
)

func (r *ApplicationReconciler) notify(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release, obs rolloutObservation) {
	eventType, severity := eventRolloutSucceeded, platformevents.SeverityInfo
	if obs.Phase == paasv1beta1.ReleasePhaseFailed {
		eventType, severity = eventRolloutFailed, platformevents.SeverityError
	}
	payload, err := json.Marshal(map[string]string{
		"application_id": app.Name, "name": app.Labels[paasv1beta1.LabelName], "release_id": rel.Name, "environment_id": app.Labels[paasv1beta1.LabelEnvironmentID], "reason": obs.Reason, "message": truncate(obs.Message, maxNotificationMessageBytes),
	})
	if err != nil {
		return
	}
	r.notifier().Record(ctx, platformevents.Event{
		EventType: eventType,
		Scope:     platformevents.ScopeProject,
		Severity:  severity,
		ProjectID: app.Labels[paasv1beta1.LabelProjectID],
		Payload:   string(payload),
	})
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
