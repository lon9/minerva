package audit

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
)

// archiveObjectKey is audit/<yyyy>/<mm>/<run id>-<part>.ndjson, dated by the
// run's watermark (4.5節). The run id makes every key unique, so a write never
// replaces an earlier object.
func archiveObjectKey(watermark time.Time, runID string, part int) string {
	return fmt.Sprintf("audit/%04d/%02d/%s-%04d.ndjson", watermark.Year(), int(watermark.Month()), runID, part)
}

// archiveKeyObjectKey is where a signing key's public half is published.
func archiveKeyObjectKey(keyID string) string { return "audit/keys/" + keyID + ".pem" }

// archiveManifestKey is the run's manifest object, beside its data objects.
func archiveManifestKey(watermark time.Time, runID string) string {
	return fmt.Sprintf("audit/%04d/%02d/%s-manifest.json", watermark.Year(), int(watermark.Month()), runID)
}

// archiveEventLine is one NDJSON line. The field set mirrors AuditEvent; the
// enum-like columns stay as the lowercase strings stored in ClickHouse, and
// metadata stays the JSON string it was recorded as, so the line reproduces
// the stored row exactly.
type archiveEventLine struct {
	ID             string `json:"id"`
	ProjectID      string `json:"project_id"`
	OccurredAt     string `json:"occurred_at"`
	RecordedAt     string `json:"recorded_at"`
	ActorType      string `json:"actor_type"`
	ActorID        string `json:"actor_id"`
	Action         string `json:"action"`
	ResourceType   string `json:"resource_type"`
	ResourceID     string `json:"resource_id"`
	Outcome        string `json:"outcome"`
	RetentionClass string `json:"retention_class"`
	SourceService  string `json:"source_service"`
	TraceID        string `json:"trace_id"`
	RequestID      string `json:"request_id"`
	Metadata       string `json:"metadata"`
}

func marshalArchiveEvent(e auditchrepo.Event) ([]byte, error) {
	line, err := json.Marshal(archiveEventLine{
		ID:             e.ID,
		ProjectID:      e.ProjectID,
		OccurredAt:     e.OccurredAt.UTC().Format(time.RFC3339Nano),
		RecordedAt:     e.RecordedAt.UTC().Format(time.RFC3339Nano),
		ActorType:      e.ActorType,
		ActorID:        e.ActorID,
		Action:         e.Action,
		ResourceType:   e.ResourceType,
		ResourceID:     e.ResourceID,
		Outcome:        e.Outcome,
		RetentionClass: e.RetentionClass,
		SourceService:  e.SourceService,
		TraceID:        e.TraceID,
		RequestID:      e.RequestID,
		Metadata:       e.Metadata,
	})
	if err != nil {
		return nil, fmt.Errorf("audit: archive: marshal event %s: %w", e.ID, err)
	}
	return line, nil
}
