package workloadidentity

import (
	"context"
	"encoding/json"

	"github.com/lon9/minerva/pkg/auditlog"
)

// Audit names for the token exchange (DES-10, ADR-0048 Decision 11).
const (
	AuditActionExchange = "iam.workloadidentities.exchange"

	auditResourceBinding = "workload_identity_binding"

	// auditActorAnonymous is the actor of an exchange refused before it was known
	// which ServiceAccount asked. A fixed value, never anything the caller sent.
	auditActorAnonymous = "anonymous"

	// The reason on a refused or failed exchange: a closed set, so a caller cannot
	// put text of its own into the trail. It is recorded for the operator only; the
	// caller still gets the one indistinguishable Unauthenticated (types.go).
	reasonInvalidToken        = "invalid_token"
	reasonNoBinding           = "no_binding"
	reasonAudienceMismatch    = "audience_mismatch"
	reasonBindingLookupFailed = "binding_lookup_failed"
	reasonUpstreamFailed      = "upstream_failed"

	maxAuditIdentityFieldBytes = 256
)

// exchangeAudit records ExchangeService's outcomes. A nil *exchangeAudit records
// nothing. Recording never changes an exchange's result: auditlog.Recorder.Record
// neither blocks nor fails. Success is the high-volume outcome and rides the
// client's sheddable lane; denied and error ride the priority lane, and repeated
// denials by one actor fold into one per window (pkg/auditlog).
type exchangeAudit struct {
	recorder  auditlog.Recorder
	projectID string
}

func (a *exchangeAudit) succeeded(ctx context.Context, b Binding, v VerifiedToken) {
	a.record(ctx, auditlog.OutcomeSuccess, b.ServiceAccountID, b.ID, v, "")
}

func (a *exchangeAudit) denied(ctx context.Context, serviceAccountID string, v VerifiedToken, reason string) {
	a.record(ctx, auditlog.OutcomeDenied, serviceAccountID, "", v, reason)
}

func (a *exchangeAudit) failed(ctx context.Context, b Binding, v VerifiedToken, reason string) {
	a.record(ctx, auditlog.OutcomeError, b.ServiceAccountID, b.ID, v, reason)
}

// record sends one event. The issuer and subject come only from a token whose
// signature was verified (never from an unverified one), and are bounded.
func (a *exchangeAudit) record(ctx context.Context, outcome auditlog.Outcome, serviceAccountID, bindingID string, v VerifiedToken, reason string) {
	if a == nil {
		return
	}
	actor := serviceAccountID
	if actor == "" {
		actor = auditActorAnonymous
	}
	a.recorder.Record(ctx, auditlog.Event{
		ProjectID:    a.projectID,
		ActorType:    auditlog.ActorServiceAccount,
		ActorID:      actor,
		Action:       AuditActionExchange,
		ResourceType: auditResourceBinding,
		ResourceID:   bindingID,
		Outcome:      outcome,
		Metadata:     exchangeMetadata(v, reason),
	})
}

func exchangeMetadata(v VerifiedToken, reason string) string {
	b, err := json.Marshal(struct {
		Reason  string `json:"reason,omitempty"`
		Issuer  string `json:"issuer,omitempty"`
		Subject string `json:"subject,omitempty"`
	}{Reason: reason, Issuer: truncate(v.Issuer, maxAuditIdentityFieldBytes), Subject: truncate(v.Subject, maxAuditIdentityFieldBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
