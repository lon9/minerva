package build

import (
	"context"
	"encoding/json"
	"log/slog"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	eventBuildSucceeded = "build.succeeded"
	eventBuildFailed    = "build.failed"

	// maxNotificationMessageBytes bounds the free-text message copied into an
	// event, which platformevents drops rather than resends when oversized.
	maxNotificationMessageBytes = 512
)

// applicationName is the name of the Application b builds for, shown in place of
// the Build's id. It is "" for a Build without one, or when it cannot be read: a
// missing name never holds a notification back.
func (r *BuildReconciler) applicationName(ctx context.Context, b *paasv1beta1.Build) string {
	if b.Spec.ApplicationRef == "" {
		return ""
	}
	var app paasv1beta1.Application
	if err := r.Get(ctx, client.ObjectKey{Namespace: b.Namespace, Name: b.Spec.ApplicationRef}, &app); err != nil {
		slog.DebugContext(ctx, "build: read the application of a finished build", "build_id", b.Name, "error", err)
		return ""
	}
	return app.Labels[paasv1beta1.LabelName]
}

// notifyFinished tells the Build's project that it reached a terminal phase.
// It runs only after the terminal status was written, so a conflict-retried
// finish sends one event, and a Build already terminal never reaches finish.
func (r *BuildReconciler) notifyFinished(ctx context.Context, b *paasv1beta1.Build, phase paasv1beta1.BuildPhase, reason, message, imageRef string) {
	// A cancellation is the user's own act, not something to be told about.
	if r.Notifications == nil || phase == paasv1beta1.BuildPhaseCancelled {
		return
	}
	eventType, severity := eventBuildSucceeded, platformevents.SeverityInfo
	if phase != paasv1beta1.BuildPhaseSucceeded {
		eventType, severity = eventBuildFailed, platformevents.SeverityError
	}
	fields := map[string]string{
		"build_id":       b.Name,
		"environment_id": b.Labels[paasv1beta1.LabelEnvironmentID],
		"reason":         reason,
		"message":        truncateUTF8(message, maxNotificationMessageBytes),
	}
	if imageRef != "" {
		fields["image_ref"] = imageRef
	}
	if name := r.applicationName(ctx, b); name != "" {
		fields["name"] = name
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return
	}
	r.Notifications.Record(ctx, platformevents.Event{
		EventType: eventType,
		Scope:     platformevents.ScopeProject,
		Severity:  severity,
		ProjectID: b.Labels[paasv1beta1.LabelProjectID],
		Payload:   string(payload),
	})
}
