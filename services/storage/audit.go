package storage

import (
	"context"
	"encoding/json"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionBucketCreate  = "storage.buckets.create"
	auditActionBucketDelete  = "storage.buckets.delete"
	auditActionBucketUpdate  = "storage.buckets.update"
	auditActionBucketRestore = "storage.buckets.restore"
	// auditActionCredentialsIssue records that temporary data credentials were
	// issued. Only the granted accesses are recorded, never the credentials.
	auditActionCredentialsIssue = "storage.credentials.issue"

	auditResourceBucket = "bucket"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata: the writer refuses an event whose metadata exceeds 16 KiB.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record successful bucket mutations.
// Recording never changes an RPC's result.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// recordEvent records one successful operation on a bucket, attributed to the
// caller in req's ForwardAuth headers. A request with no identifiable caller
// is not recorded: an event needs an actor.
func (s *Server) recordEvent(ctx context.Context, projectID, action, bucketName, metadata string) {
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
		ResourceType: auditResourceBucket,
		ResourceID:   bucketName,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

func bucketEventMetadata(environmentRef string) string {
	b, err := json.Marshal(struct {
		EnvironmentRef string `json:"environment_ref,omitempty"`
	}{EnvironmentRef: truncateUTF8(environmentRef, maxAuditFieldBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

func credentialsEventMetadata(accesses []DataAccess) string {
	b, err := json.Marshal(struct {
		Accesses []DataAccess `json:"accesses"`
	}{Accesses: accesses})
	if err != nil {
		return ""
	}
	return string(b)
}

// truncateUTF8 cuts s to at most max bytes without splitting a rune.
func truncateUTF8(s string, max int) string {
	return idfmt.TruncateUTF8(s, max)
}
