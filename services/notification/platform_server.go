package notification

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/oklog/ulid/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/platformevents"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
)

// PlatformServer implements the Operator-or-trusted-system-service NotificationPlatformAdminService
// (notification-service-design.md 2章/7章, the same ADR-0022 shape
// services/audit.PlatformServer follows for AuditPlatformAdminService). It serves
// the same three RPCs as NotificationService (ListNotifications,
// WatchNotifications, MarkAsRead), scoped to the caller's own principal
// exactly like QueryServer - the recipient is always the calling Operator,
// never a request field, so no Operator can read another's notifications
// through this API.
//
// The guard is the is_operator claim (ADR-0049), read from ForwardAuth's
// headers: no IAM CheckPermission call is made, and cmd/notification-admin
// must only reach this handler through the internal Traefik entrypoint, never
// the public one (mirrors cmd/audit-admin's PlatformHTTPAddr).
// EventSender is what SendNotification needs to publish an Operator-authored
// event to notification-worker's ingest, exactly the same path any other
// source service's event takes (pkg/platformevents, ADR-0053) - PlatformServer
// is never itself a second writer of notification_events. Flush blocks until
// notification-worker has answered for the just-recorded event, so
// SendNotification can confirm success/failure to the Operator synchronously
// instead of Record's usual fire-and-forget. *platformevents.Client satisfies
// this directly.
type EventSender interface {
	Record(ctx context.Context, e platformevents.Event)
	Flush(ctx context.Context) error
}

type PlatformServer struct {
	notificationv1connect.UnimplementedNotificationPlatformAdminServiceHandler
	// query does the actual work: PlatformServer only adds the operator
	// check in front of the exact same recipient-scoped logic QueryServer
	// already implements for NotificationService, so the two never drift.
	query  *QueryServer
	sender EventSender
}

var _ notificationv1connect.NotificationPlatformAdminServiceHandler = (*PlatformServer)(nil)

// NewPlatformServer builds a PlatformServer over the same QueryDeps as
// QueryServer (they share storage and the Broker: both read/write the same
// notification_events row, just through different guards). NewQueryServer's
// validation of Events/Reads/Broker stands in for PlatformDeps' own, so a
// wiring slip here fails the same way. sender is required (nil refused): a
// PlatformServer that cannot confirm delivery must not offer SendNotification
// at all.
func NewPlatformServer(deps QueryDeps, sender EventSender) (*PlatformServer, error) {
	q, err := NewQueryServer(deps)
	if err != nil {
		return nil, err
	}
	if sender == nil {
		return nil, errors.New("notification: NewPlatformServer requires an EventSender")
	}
	return &PlatformServer{query: q, sender: sender}, nil
}

// requireOperatorOrTrustedSystemService identifies the caller from
// ForwardAuth's headers and admits a Platform Operator or a trusted system
// service (ADR-0049, ADR-0125), so platform automation can use the SDK too.
func requireOperatorOrTrustedSystemService(ctx context.Context) error {
	return caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx)
}

// ListNotifications returns one keyset page of the calling Operator's own
// notifications, newest first.
func (s *PlatformServer) ListNotifications(ctx context.Context, req *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
	if err := requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	return s.query.ListNotifications(ctx, req)
}

// WatchNotifications streams every notification visible to the calling
// Operator from the moment the stream opens, real time - identical to
// QueryServer.WatchNotifications once the operator check passes.
func (s *PlatformServer) WatchNotifications(ctx context.Context, req *notificationv1.WatchNotificationsRequest, stream notificationv1connect.NotificationPlatformAdminServiceWatchNotificationsServerStream) error {
	if err := requireOperatorOrTrustedSystemService(ctx); err != nil {
		return err
	}
	return s.query.watch(ctx, stream)
}

// MarkAsRead marks one notification read for the calling Operator.
func (s *PlatformServer) MarkAsRead(ctx context.Context, req *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
	if err := requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	return s.query.MarkAsRead(ctx, req)
}

// SendNotification lets an Operator author and send a notification directly
// (unlike ListNotifications/WatchNotifications/MarkAsRead above, which only
// ever act on the caller's own). It builds a platformevents.Event exactly
// like any other source service would and publishes it through sender -
// there is no special wire format for an Operator-authored message: the text
// becomes event_type verbatim (notification.proto's "free display string"),
// rendered by every bell with no special-casing, and payload stays empty.
func (s *PlatformServer) SendNotification(ctx context.Context, req *notificationv1.SendNotificationRequest) (*notificationv1.SendNotificationResponse, error) {
	if err := requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	event, err := buildOperatorEvent(req)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}

	s.sender.Record(ctx, event)
	if err := s.sender.Flush(ctx); err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	}
	return &notificationv1.SendNotificationResponse{NotificationId: event.ID}, nil
}

// buildOperatorEvent validates req and turns it into the platformevents.Event
// SendNotification publishes. message becomes event_type, so it is validated
// against the same cap validateEvent enforces for every other source
// service's event_type (maxEventTypeLength, validate.go) - Flush only
// reports whether notification-worker answered, never *why* it rejected a
// particular event, so an oversized message must be caught here or the
// Operator would see a confusing CodeUnavailable instead of a clear reason.
func buildOperatorEvent(req *notificationv1.SendNotificationRequest) (platformevents.Event, error) {
	scope, err := operatorEventScope(req.GetScope())
	if err != nil {
		return platformevents.Event{}, err
	}
	message := req.GetMessage()
	if message == "" {
		return platformevents.Event{}, errors.New("notification: message is required")
	}
	if len(message) > maxEventTypeLength {
		return platformevents.Event{}, errors.New("notification: message is longer than the notification display limit")
	}
	if scope == platformevents.ScopeProject && req.GetProjectId() == "" {
		return platformevents.Event{}, errors.New("notification: project_id is required for scope=PROJECT")
	}
	if scope == platformevents.ScopePrincipal && req.GetPrincipalId() == "" {
		return platformevents.Event{}, errors.New("notification: principal_id is required for scope=PRINCIPAL")
	}
	return platformevents.Event{
		ID:          ulid.Make().String(),
		EventType:   message,
		Scope:       scope,
		Severity:    operatorEventSeverity(req.GetSeverity()),
		ProjectID:   req.GetProjectId(),
		PrincipalID: req.GetPrincipalId(),
	}, nil
}

// operatorEventSeverity maps the wire Severity to platformevents.Severity.
// Unlike scope, an Operator is not required to pick one - SEVERITY_UNSPECIFIED
// (the zero value, so an Operator who never sees a severity control still
// works) defaults to SeverityInfo, mirroring notification_events.severity's
// own DEFAULT 'INFO' (migration 000004).
func operatorEventSeverity(s notificationv1.Severity) platformevents.Severity {
	switch s {
	case notificationv1.Severity_SEVERITY_WARNING:
		return platformevents.SeverityWarning
	case notificationv1.Severity_SEVERITY_ERROR:
		return platformevents.SeverityError
	}
	return platformevents.SeverityInfo
}

// operatorEventScope maps the wire Scope to platformevents.Scope, refusing
// anything SendNotification does not support (SCOPE_UNSPECIFIED only -
// PRINCIPAL/PROJECT/GLOBAL/OPERATOR are all valid Operator-authored targets).
func operatorEventScope(s notificationv1.Scope) (platformevents.Scope, error) {
	switch s {
	case notificationv1.Scope_SCOPE_PRINCIPAL:
		return platformevents.ScopePrincipal, nil
	case notificationv1.Scope_SCOPE_PROJECT:
		return platformevents.ScopeProject, nil
	case notificationv1.Scope_SCOPE_GLOBAL:
		return platformevents.ScopeGlobal, nil
	case notificationv1.Scope_SCOPE_OPERATOR:
		return platformevents.ScopeOperator, nil
	default:
		return "", errors.New("notification: scope must be PRINCIPAL, PROJECT, GLOBAL or OPERATOR")
	}
}
