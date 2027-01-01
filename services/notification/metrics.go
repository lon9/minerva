package notification

import "context"

// Metrics is what the ingest path reports. The production implementation is
// OTel-backed (NewOTelMetrics); tests use a fake or nopMetrics. source is the
// sender's source_service.
type Metrics interface {
	// EventsAccepted counts events committed to Postgres, including a
	// duplicate resend accepted idempotently (design doc 3.2節).
	EventsAccepted(ctx context.Context, source string, n int)
	// EventsRejected counts events refused by validation, labelled by one of
	// the reason* values in validate.go.
	EventsRejected(ctx context.Context, source, reason string, n int)
	// AuthRejected counts ingest calls refused by the auth interceptor,
	// labelled by one of the authReason* values. A call refused for
	// authentication has no trustworthy source_service, so it carries no
	// source label.
	AuthRejected(ctx context.Context, reason string)
	// IAMAdminCall counts one call to IamAdminService during PROJECT-scope
	// fan-out (ListRoleBindings/ListGroupMembers), labelled by rpc. Design
	// doc 4.1節 assumes IAM Admin (a low-frequency, write-centric process)
	// only sees RoleBinding/Group list traffic from fan-out, not the
	// high-frequency permission checks (those go to IAM Authz's cached
	// CheckPermission instead) - a sustained rise here is the signal that
	// assumption needs revisiting before it becomes a bottleneck.
	IAMAdminCall(ctx context.Context, rpc string)
	// FanOutFailed counts one event the fan-out worker gave up on, so nobody
	// receives it.
	FanOutFailed(ctx context.Context, source string)
}

// nopMetrics discards everything. It is the default when no Metrics is given.
type nopMetrics struct{}

func (nopMetrics) EventsAccepted(context.Context, string, int)         {}
func (nopMetrics) EventsRejected(context.Context, string, string, int) {}
func (nopMetrics) AuthRejected(context.Context, string)                {}
func (nopMetrics) IAMAdminCall(context.Context, string)                {}
func (nopMetrics) FanOutFailed(context.Context, string)                {}
