package kv

import (
	"context"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionCreate = "kv.stores.create"
	auditActionUpdate = "kv.stores.update"
	auditActionDelete = "kv.stores.delete"
	auditActionStop   = "kv.stores.stop"
	auditActionStart  = "kv.stores.start"

	// The credentials events carry no secret: only who did it and to which store.
	auditActionCredentialsRead   = "kv.credentials.read"
	auditActionCredentialsRotate = "kv.credentials.rotate"

	auditResourceKV = "kv"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's metadata: the
// writer refuses an event whose metadata exceeds 16 KiB and never resends it.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record successful write operations. Without it, or with a
// nil recorder, nothing is recorded. Recording never changes an RPC's result.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// recordEvent records one successful operation, attributed to the caller in req's ForwardAuth
// headers and scoped to projectID. A request with no identifiable caller is not recorded.
func recordEvent(ctx context.Context, rec auditlog.Recorder, projectID, action, resourceID, metadata string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	rec.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    auditcaller.ActorType(c),
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: auditResourceKV,
		ResourceID:   resourceID,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

// kvEventMetadata describes a KVStore's settings after a create or update.
func kvEventMetadata(environmentID string, kv *paasv1beta1.KVStore, extra ...string) string {
	return eventMetadata(append([]string{
		"environment_id", environmentID,
		"display_name", kv.Spec.DisplayName,
		"plan", string(kv.Spec.Plan),
		"eviction_policy", string(kv.Spec.EvictionPolicy),
	}, extra...)...)
}

// eventMetadata renders key/value pairs as a JSON object, dropping empty values and truncating
// the rest to maxAuditFieldBytes.
func eventMetadata(pairs ...string) string {
	return auditlog.MetadataJSON(maxAuditFieldBytes, pairs...)
}
