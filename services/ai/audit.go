package ai

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb. The
// audit source_service is "ai", matched exactly against the Operator's
// service_name.
const (
	auditActionCredentialCreate  = "ai.credentials.create"
	auditActionCredentialUpdate  = "ai.credentials.update"
	auditActionCredentialDelete  = "ai.credentials.delete"
	auditActionCredentialEnable  = "ai.credentials.enable"
	auditActionCredentialDisable = "ai.credentials.disable"
	auditActionCredentialVerify  = "ai.credentials.verify"

	auditResourceCredential = "ai_credential"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata: the writer refuses an event whose metadata exceeds 16 KiB and never
// resends it.
const maxAuditFieldBytes = 256

// CredentialAuditor records credential changes and verification failures. A
// nil *CredentialAuditor records nothing. Recording never changes an RPC's
// result: auditlog.Recorder.Record neither blocks nor fails.
//
// Events carry no key material: the API key is never an input here, and the
// error text is already redacted by sanitizeError.
type CredentialAuditor struct {
	rec               auditlog.Recorder
	internalProjectID string
}

// NewCredentialAuditor wires an auditor. PROJECT credentials are recorded under
// their project; ORGANIZATION and OPERATOR credentials have no tenant project,
// so they are recorded under internalProjectID, the platform-scope Project the
// Organization service uses for the same reason. A nil rec yields a nil
// (recording nothing) auditor.
func NewCredentialAuditor(rec auditlog.Recorder, internalProjectID string) *CredentialAuditor {
	if rec == nil {
		return nil
	}
	return &CredentialAuditor{rec: rec, internalProjectID: internalProjectID}
}

// credentialEvent describes one audited operation. ResourceID is empty when
// the operation failed before a row existed.
type credentialEvent struct {
	Action     string
	Outcome    auditlog.Outcome
	Scope      string
	ScopeID    string
	ResourceID string
	Provider   string
	FastModel  string
	SmartModel string
	// KeyChanged is set for updates.
	KeyChanged *bool
	// Error is the redacted provider failure of a failed verification.
	Error string
}

// eventFor describes an operation on an existing row.
func eventFor(action string, outcome auditlog.Outcome, row airepo.Credential) credentialEvent {
	return credentialEvent{
		Action: action, Outcome: outcome, Scope: row.Scope, ScopeID: row.ScopeID, ResourceID: row.ID,
		Provider: row.Provider, FastModel: row.FastModel, SmartModel: row.SmartModel,
	}
}

func (a *CredentialAuditor) record(ctx context.Context, ev credentialEvent) {
	if a == nil {
		return
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		// Rejected before reaching the operation; an event needs an actor.
		return
	}
	actorType := auditcaller.ActorType(c)
	projectID := a.internalProjectID
	if ev.Scope == airepo.ScopeProject {
		projectID = ev.ScopeID
	}
	a.rec.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       ev.Action,
		ResourceType: auditResourceCredential,
		ResourceID:   ev.ResourceID,
		Outcome:      ev.Outcome,
		Metadata:     auditlog.MetadataWithClientID(ev.metadata(), c.ClientID),
	})
}

func (ev credentialEvent) metadata() string {
	fields := map[string]any{"scope": ev.Scope}
	if ev.Scope == airepo.ScopeOrganization {
		fields["organization_id"] = ev.ScopeID
	}
	for k, v := range map[string]string{"provider": ev.Provider, "fast_model": ev.FastModel, "smart_model": ev.SmartModel} {
		if v != "" {
			fields[k] = idfmt.TruncateUTF8(v, maxAuditFieldBytes)
		}
	}
	if ev.KeyChanged != nil {
		fields["key_changed"] = *ev.KeyChanged
	}
	if ev.Error != "" {
		fields["error"] = idfmt.TruncateUTF8(ev.Error, maxLastErrorBytes)
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	return string(b)
}

// verificationFailure is the error of a create or update rejected because the
// provider probe failed. It keeps the redacted message for the audit event.
type verificationFailure struct{ msg string }

func (e *verificationFailure) Error() string {
	return "ai: credential verification failed: " + e.msg
}

// verificationMessage returns the redacted provider message when err is a
// rejected verification.
func verificationMessage(err error) (string, bool) {
	if vf, ok := errors.AsType[*verificationFailure](err); ok {
		return vf.msg, true
	}
	return "", false
}

func enabledAction(enabled bool) string {
	if enabled {
		return auditActionCredentialEnable
	}
	return auditActionCredentialDisable
}

// verifyEvent describes a VerifyAiCredential run. A provider failure is state,
// not an RPC error, so it is recorded as outcome=error here.
func verifyEvent(row airepo.Credential) credentialEvent {
	outcome := auditlog.OutcomeSuccess
	if row.LastError != "" {
		outcome = auditlog.OutcomeError
	}
	ev := eventFor(auditActionCredentialVerify, outcome, row)
	ev.Error = row.LastError
	return ev
}

// recordRejectedVerification records a create or update that failed because
// the provider probe failed. Any other failure (denied, invalid input, store)
// is not recorded.
func (a *CredentialAuditor) recordRejectedVerification(ctx context.Context, err error, ev credentialEvent) {
	msg, ok := verificationMessage(err)
	if !ok {
		return
	}
	ev.Outcome = auditlog.OutcomeError
	ev.Error = msg
	a.record(ctx, ev)
}
