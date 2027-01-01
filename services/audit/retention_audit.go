package audit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/permcheck"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionRetentionUpdate = "audit.retentionpolicies.update"
	auditResourceRetention     = "retention_policy"
)

// maxAuditBucketBytes bounds the bucket name copied into an event's metadata:
// the writer refuses an event whose metadata is over 16 KiB, and the name is
// caller-controlled.
const maxAuditBucketBytes = 256

// retentionChange is what an UpdateRetentionPolicy call tried to do, gathered
// as the call proceeds so a failure can still say how far it got.
type retentionChange struct {
	// old is nil until the stored policy was read.
	old *auditrepo.RetentionPolicy
	// requested is the policy the caller asked for; only meaningful once
	// requestedKnown is set, i.e. after the input passed validation.
	requested         auditrepo.RetentionPolicy
	requestedKnown    bool
	archiveDisableAck bool
}

// recordRetentionUpdate records the outcome of an UpdateRetentionPolicy call.
// The policy decides when events are deleted, so a compromised
// audit.retentionpolicies.update account switching archive off must leave a trace in
// the tenant's own trail (audit-log-design.md 1.1節), refused attempts
// included.
//
// A caller's own mistake (invalid input, a locked bucket, a missing
// confirmation) is not recorded: nothing changed and nothing was refused.
// A request with no identifiable caller is not recorded either: an event needs
// an actor.
func (s *QueryServer) recordRetentionUpdate(ctx context.Context, projectID string, change retentionChange, callErr error) {
	outcome, ok := retentionOutcome(callErr)
	if !ok {
		return
	}
	// project_id comes from the request and a refused caller controls it, so
	// events are recorded only under the shape of a real project ID: otherwise
	// any principal could write events under arbitrary scopes by being denied.
	if !auditlog.ValidProjectID(projectID) {
		return
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	// ValidProjectID accepts either case and Postgres stores a uuid in
	// lowercase: the event goes under the form a tenant's own queries use.
	projectID = strings.ToLower(projectID)
	s.deps.Audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       auditActionRetentionUpdate,
		ResourceType: auditResourceRetention,
		ResourceID:   projectID,
		Outcome:      outcome,
		Metadata:     auditlog.MetadataWithClientID(retentionMetadata(outcome, change), c.ClientID),
	})
}

// retentionOutcome maps an UpdateRetentionPolicy error to the outcome to
// record. ok is false for errors that are not outcomes of the policy.
// permcheck.ErrCheckFailed separates the permission check itself failing from a
// real refusal: the RPC fails closed either way, but an outage must not read as
// the caller being refused.
func retentionOutcome(err error) (outcome auditlog.Outcome, ok bool) {
	if err == nil {
		return auditlog.OutcomeSuccess, true
	}
	if errors.Is(err, permcheck.ErrCheckFailed) {
		return auditlog.OutcomeError, true
	}
	switch connect.CodeOf(err) {
	case connect.CodePermissionDenied:
		return auditlog.OutcomeDenied, true
	case connect.CodeInternal, connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return auditlog.OutcomeError, true
	}
	return "", false
}

// retentionMetadata is the action-specific metadata. A refused caller's
// requested values are left out: they are input from someone who was not
// allowed to make the change, and the event already says who tried it.
func retentionMetadata(outcome auditlog.Outcome, change retentionChange) string {
	if outcome == auditlog.OutcomeDenied || !change.requestedKnown {
		return ""
	}
	fields := struct {
		OldRetentionClass       string `json:"old_retention_class,omitempty"`
		NewRetentionClass       string `json:"new_retention_class"`
		OldArchiveEnabled       *bool  `json:"old_archive_enabled,omitempty"`
		NewArchiveEnabled       bool   `json:"new_archive_enabled"`
		OldArchiveBucket        string `json:"old_archive_bucket"`
		NewArchiveBucket        string `json:"new_archive_bucket"`
		ArchiveDisableConfirmed bool   `json:"archive_disable_confirmed"`
	}{
		NewRetentionClass:       change.requested.RetentionClass,
		NewArchiveEnabled:       change.requested.ArchiveEnabled,
		NewArchiveBucket:        idfmt.TruncateUTF8(change.requested.ArchiveBucket, maxAuditBucketBytes),
		ArchiveDisableConfirmed: change.archiveDisableAck,
	}
	if change.old != nil {
		enabled := change.old.ArchiveEnabled
		fields.OldRetentionClass = change.old.RetentionClass
		fields.OldArchiveEnabled = &enabled
		fields.OldArchiveBucket = idfmt.TruncateUTF8(change.old.ArchiveBucket, maxAuditBucketBytes)
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	return string(b)
}
