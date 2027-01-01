package webhook

import (
	"context"
	"encoding/json"
	"testing"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
)

type recorderStub struct{ events []auditlog.Event }

func (r *recorderStub) Record(_ context.Context, e auditlog.Event) { r.events = append(r.events, e) }

func TestAuditTriggeredRecordsWebhookTriggerAndCommit(t *testing.T) {
	rec := &recorderStub{}
	hook := AuditTriggered(rec, "application-webhook")
	app := autoBuildApp(true)
	b := &paasv1beta1.Build{Name: "build-9"}

	hook(context.Background(), app, b, sha1Hex)

	if len(rec.events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(rec.events))
	}
	e := rec.events[0]
	if e.ProjectID != testProjectID || e.ActorType != auditlog.ActorServiceAccount || e.ActorID != "application-webhook" ||
		e.Action != "application.builds.webhookTrigger" || e.ResourceType != "build" || e.ResourceID != "build-9" || e.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("event = %+v", e)
	}
	var meta map[string]string
	if err := json.Unmarshal([]byte(e.Metadata), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["trigger"] != "webhook" || meta["commit"] != sha1Hex || meta["application_id"] != testAppID || meta["environment_id"] != testEnvID {
		t.Errorf("metadata = %v", meta)
	}
}
