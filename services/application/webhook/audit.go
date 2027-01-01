package webhook

import (
	"context"
	"encoding/json"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
)

// auditActionWebhookTrigger is service.resource.verb (audit-log-design.md 4.1節).
// It is distinct from build.builds.create so a query can tell a push-started
// Build from a manual one without parsing metadata.
const auditActionWebhookTrigger = "application.builds.webhookTrigger"

// AuditTriggered returns an OnBuildTriggered hook that records each webhook
// Build with trigger=webhook and the commit (ADR-0084). The actor is the
// receiver's own service account: the sender is authenticated by the
// Application's secret, not as a principal.
func AuditTriggered(r auditlog.Recorder, actorID string) func(context.Context, *paasv1beta1.Application, *paasv1beta1.Build, string) {
	return func(ctx context.Context, app *paasv1beta1.Application, b *paasv1beta1.Build, commit string) {
		fields := map[string]string{
			"environment_id": app.Labels[paasv1beta1.LabelEnvironmentID],
			"application_id": app.Name,
			"trigger":        paasv1beta1.BuildTriggerWebhook,
			"commit":         commit,
		}
		// A GitHub App delivery id lets a redelivery be told apart from a new push.
		if id := DeliveryID(ctx); id != "" {
			fields["delivery_id"] = id
		}
		meta, err := json.Marshal(fields)
		if err != nil {
			return
		}
		r.Record(ctx, auditlog.Event{
			ProjectID:    app.Labels[paasv1beta1.LabelProjectID],
			ActorType:    auditlog.ActorServiceAccount,
			ActorID:      actorID,
			Action:       auditActionWebhookTrigger,
			ResourceType: "build",
			ResourceID:   b.Name,
			Outcome:      auditlog.OutcomeSuccess,
			Metadata:     string(meta),
		})
	}
}
