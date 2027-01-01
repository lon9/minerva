package orchestrator

import (
	"context"
	"encoding/json"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	eventFunctionDeployed = "function.deployed"
	eventFunctionFailed   = "function.failed"
)

// notify records a project-scoped event when a FunctionVersion enters Ready or
// Failed. Other phases are not terminal and produce no event.
func (r *FunctionReconciler) notify(ctx context.Context, fn *paasv1beta1.Function, obs functionObservation) {
	var eventType string
	var severity platformevents.Severity
	switch obs.Phase {
	case paasv1beta1.FunctionVersionReady:
		eventType, severity = eventFunctionDeployed, platformevents.SeverityInfo
	case paasv1beta1.FunctionVersionFailed:
		eventType, severity = eventFunctionFailed, platformevents.SeverityError
	default:
		return
	}
	payload, err := json.Marshal(map[string]string{
		"function_id": fn.Name, "name": fn.Labels[paasv1beta1.LabelName], "function_version_id": obs.Version.Name, "environment_id": fn.Labels[paasv1beta1.LabelEnvironmentID], "reason": obs.Reason, "message": truncate(obs.Message, maxNotificationMessageBytes),
	})
	if err != nil {
		return
	}
	r.notifier().Record(ctx, platformevents.Event{
		EventType: eventType,
		Scope:     platformevents.ScopeProject,
		Severity:  severity,
		ProjectID: fn.Labels[paasv1beta1.LabelProjectID],
		Payload:   string(payload),
	})
}
