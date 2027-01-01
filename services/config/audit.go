package config

import (
	"context"
	"encoding/json"
	"slices"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionConfigCreate = "config.configs.create"
	auditActionConfigDelete = "config.configs.delete"

	auditResourceConfig = "config"
)

// maxAuditFieldBytes bounds each key name copied into an event's metadata: the
// writer refuses an event whose metadata exceeds 16 KiB and never resends it.
// maxKeys (256) keys at this length stay well inside that.
const maxAuditFieldBytes = 48

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record successful create and delete
// operations. Without it, or with a nil recorder, nothing is recorded.
// Recording never changes an RPC's result: auditlog.Recorder.Record neither
// blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// recordEvent records one successful operation on a ConfigRevision, attributed
// to the caller in req's ForwardAuth headers and scoped to projectID. A request
// with no identifiable caller is not recorded: an event needs an actor.
func (s *Server) recordEvent(ctx context.Context, projectID, action string, rev *paasv1beta1.ConfigRevision) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: auditResourceConfig,
		ResourceID:   rev.Name,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(revisionEventMetadata(rev), c.ClientID),
	})
}

// revisionEventMetadata holds key names only (ADR-0078): no value is ever audited.
// Which secret versions were read is recorded by the Secret Service itself.
func revisionEventMetadata(r *paasv1beta1.ConfigRevision) string {
	b, err := json.Marshal(struct {
		EnvironmentID string   `json:"environment_id"`
		ConfigName    string   `json:"config_name"`
		Revision      int32    `json:"revision"`
		DataKeys      []string `json:"data_keys"`
		SecretKeys    []string `json:"secret_keys"`
		// The stores whose credentials the revision hands to the workload.
		KVIDs       []string `json:"kv_ids,omitempty"`
		DatabaseIDs []string `json:"database_ids,omitempty"`
	}{
		EnvironmentID: idfmt.TruncateUTF8(r.Labels[paasv1beta1.LabelEnvironmentID], 256),
		ConfigName:    idfmt.TruncateUTF8(r.Spec.ConfigName, 256),
		Revision:      r.Spec.Revision,
		DataKeys:      truncateAll(sortedKeys(r.Spec.Data)),
		SecretKeys:    truncateAll(secretRefNames(r.Spec.SecretRefs)),
		KVIDs:         referencedIDs(r.Spec.KVRefs, func(ref paasv1beta1.KVRef) string { return ref.KVID }),
		DatabaseIDs:   referencedIDs(r.Spec.DatabaseRefs, func(ref paasv1beta1.DatabaseRef) string { return ref.DatabaseID }),
	})
	if err != nil {
		return ""
	}
	return string(b)
}

func secretRefNames(refs []paasv1beta1.SecretRef) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Name
	}
	return out
}

// referencedIDs returns the distinct ids refs point at, sorted.
func referencedIDs[T any](refs []T, id func(T) string) []string {
	ids := make([]string, len(refs))
	for i, ref := range refs {
		ids[i] = idfmt.TruncateUTF8(id(ref), maxAuditFieldBytes)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func truncateAll(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = idfmt.TruncateUTF8(k, maxAuditFieldBytes)
	}
	return out
}
