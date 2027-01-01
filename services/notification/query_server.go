package notification

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/tokenlifetime"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
)

// EventReader is the read side of notificationrepo.EventRepository that
// QueryServer needs. *notificationrepo.EventRepository satisfies it.
type EventReader interface {
	List(ctx context.Context, recipientID string, opts notificationrepo.ListOptions) (notificationrepo.Page, error)
	Visible(ctx context.Context, recipientID, eventID string) (bool, error)
	CountUnread(ctx context.Context, recipientID string) (int64, error)
	Watermark(ctx context.Context, recipientID string) (notificationrepo.Cursor, error)
	ListSince(ctx context.Context, recipientID string, after notificationrepo.Cursor, limit int) ([]notificationrepo.EventWithRead, error)
}

// Subscriber is the subset of *Broker (broker.go) WatchNotifications needs.
type Subscriber interface {
	Subscribe(recipientID string) (wake <-chan struct{}, unsubscribe func())
}

// ReadWriter is the write side of notificationrepo.ReadRepository that
// QueryServer needs. *notificationrepo.ReadRepository satisfies it.
type ReadWriter interface {
	MarkRead(ctx context.Context, recipientID, eventID string, readAt time.Time) error
	MarkAllRead(ctx context.Context, recipientID string, readAt time.Time) (int64, error)
}

// QueryDeps are the collaborators of QueryServer.
type QueryDeps struct {
	Events EventReader
	Reads  ReadWriter
	// Broker is the local notification-admin replica's pub/sub
	// (broker.go), fed by Listener's relayed Postgres NOTIFYs.
	// WatchNotifications subscribes to it for its recipient.
	Broker Subscriber
	Logger *slog.Logger
	// Destinations enables the destination RPCs (ADR-0135). Left nil, they
	// answer Unimplemented, so a notification-admin not yet wired with a key
	// ring, audit and authz still serves notifications.
	Destinations *DestinationDeps
	// MaxStreamLifetime caps a WatchNotifications stream (watch_lifetime.go).
	// Zero means defaultMaxStreamLifetime.
	MaxStreamLifetime time.Duration
}

// QueryServer implements the tenant/CLI-facing NotificationService
// (notification-service-design.md 2章・7章): ListNotifications,
// GetUnreadCount, MarkAsRead, MarkAllAsRead. The recipient is always the
// caller's own principal id, resolved from Traefik's ForwardAuth headers,
// never a request field (mirrors GetCurrentUser; notification.proto's doc
// comment: "他principalの代理として照会できない"), including WatchNotifications
// (real-time delivery over Postgres LISTEN/NOTIFY via QueryDeps.Broker,
// design doc 6章).
type QueryServer struct {
	notificationv1connect.UnimplementedNotificationServiceHandler
	deps QueryDeps
}

var _ notificationv1connect.NotificationServiceHandler = (*QueryServer)(nil)

// NewQueryServer fails without an EventReader, ReadWriter, or Broker: a
// server with no store to query/write, or nowhere to subscribe
// WatchNotifications callers, must not start silently degrading instead.
func NewQueryServer(deps QueryDeps) (*QueryServer, error) {
	if deps.Events == nil {
		return nil, errors.New("notification: QueryDeps.Events is required")
	}
	if deps.Reads == nil {
		return nil, errors.New("notification: QueryDeps.Reads is required")
	}
	if deps.Broker == nil {
		return nil, errors.New("notification: QueryDeps.Broker is required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.MaxStreamLifetime <= 0 {
		deps.MaxStreamLifetime = defaultMaxStreamLifetime
	}
	return &QueryServer{deps: deps}, nil
}

// recipientID resolves req's caller principal id from Traefik's ForwardAuth
// headers - the recipient of every NotificationService RPC is always the
// caller, never a request field.
func recipientID(ctx context.Context) (string, error) {
	return caller.PrincipalIDFromContext(ctx)
}

// ListNotifications returns one keyset page of the caller's own
// notifications, newest first (design doc 5章/7章).
func (s *QueryServer) ListNotifications(ctx context.Context, req *notificationv1.ListNotificationsRequest) (*notificationv1.ListNotificationsResponse, error) {
	recipient, err := recipientID(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetPageSize() < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "notification: page_size must not be negative")
	}
	cursor, err := decodeCursor(req.GetPageToken())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	page, err := s.deps.Events.List(ctx, recipient, notificationrepo.ListOptions{
		UnreadOnly:  req.GetUnreadOnly(),
		MinSeverity: severityName(req.GetMinSeverity()),
		Cursor:      cursor,
		PageSize:    int(req.GetPageSize()),
	})
	if err != nil {
		return nil, s.storeError(ctx, "list notifications", err)
	}
	notifications := make([]*notificationv1.Notification, len(page.Events))
	for i, e := range page.Events {
		notifications[i] = eventToProto(e)
	}
	return &notificationv1.ListNotificationsResponse{
		Notifications: notifications,
		NextPageToken: encodeCursor(page.Next),
	}, nil
}

// GetUnreadCount returns how many notifications the caller has not read yet
// (design doc 7章, the Web Console badge).
func (s *QueryServer) GetUnreadCount(ctx context.Context, req *notificationv1.GetUnreadCountRequest) (*notificationv1.GetUnreadCountResponse, error) {
	recipient, err := recipientID(ctx)
	if err != nil {
		return nil, err
	}
	count, err := s.deps.Events.CountUnread(ctx, recipient)
	if err != nil {
		return nil, s.storeError(ctx, "get unread count", err)
	}
	return &notificationv1.GetUnreadCountResponse{UnreadCount: count}, nil
}

// watchPageSize bounds each catch-up fetch inside WatchNotifications - an
// implementation detail (like listPageSize in fanout.go), never a request
// field.
const watchPageSize = 100

// WatchNotifications streams every notification visible to the caller from
// the moment the stream opens, real time (design doc 6章). It never replays
// history beyond that moment - a reconnecting client uses ListNotifications
// to catch up on anything it missed while disconnected. The stream ends
// without an error when the caller's token expires (tokenlifetime.Remaining).
func (s *QueryServer) WatchNotifications(ctx context.Context, req *notificationv1.WatchNotificationsRequest, stream notificationv1connect.NotificationServiceWatchNotificationsServerStream) error {
	return s.watch(ctx, stream)
}

// watch is WatchNotifications over any stream that can send a Notification, so
// the PlatformServer's own generated stream type shares it.
func (s *QueryServer) watch(ctx context.Context, stream notificationSender) error {
	recipient, err := recipientID(ctx)
	if err != nil {
		return err
	}

	// Subscribing before reading the watermark means an event committed
	// concurrently with this call is never lost: either Watermark already
	// reflects it, or its NOTIFY arrives after Subscribe and wakes this
	// stream to pick it up on a later drain.
	wake, unsubscribe := s.deps.Broker.Subscribe(recipient)
	defer unsubscribe()

	var authorization string
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		authorization = info.RequestHeader().Get("Authorization")
	}
	expired := time.NewTimer(tokenlifetime.Remaining(authorization, time.Now(), s.deps.MaxStreamLifetime))
	defer expired.Stop()

	cursor, err := s.deps.Events.Watermark(ctx, recipient)
	if err != nil {
		return s.storeError(ctx, "watch notifications: initial watermark", err)
	}

	for {
		if err := s.drain(ctx, stream, recipient, &cursor); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-expired.C:
			return nil
		case <-wake:
		}
	}
}

// drain sends every event visible to recipient after cursor, advancing it,
// until a fetch returns fewer than watchPageSize events (caught up for now).
func (s *QueryServer) drain(ctx context.Context, stream notificationSender, recipient string, cursor *notificationrepo.Cursor) error {
	for {
		events, err := s.deps.Events.ListSince(ctx, recipient, *cursor, watchPageSize)
		if err != nil {
			return s.storeError(ctx, "watch notifications: catch up", err)
		}
		for _, e := range events {
			if err := stream.Send(eventToProto(e)); err != nil {
				return err
			}
			*cursor = notificationrepo.Cursor{OccurredAt: e.OccurredAt, ID: e.ID}
		}
		if len(events) < watchPageSize {
			return nil
		}
	}
}

// errNotificationNotFound is reported both for an unknown notification_id and
// for one that exists but is not addressed to the caller - the two are
// indistinguishable to the caller, same as GetAuditEvent across projects.
var errNotificationNotFound = errors.New("notification: notification not found")

// MarkAsRead marks one notification read for the caller. It refuses with
// NotFound before writing anything if the notification is not visible to
// them (EventReader.Visible), so a read row can never be created for an
// event the caller cannot see.
func (s *QueryServer) MarkAsRead(ctx context.Context, req *notificationv1.MarkAsReadRequest) (*notificationv1.MarkAsReadResponse, error) {
	recipient, err := recipientID(ctx)
	if err != nil {
		return nil, err
	}
	id := req.GetNotificationId()
	if !idfmt.IsULID(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "notification: notification_id must be a 26-character ULID")
	}
	visible, err := s.deps.Events.Visible(ctx, recipient, id)
	if err != nil {
		return nil, s.storeError(ctx, "check notification visibility", err)
	}
	if !visible {
		return nil, connect.NewError(connect.CodeNotFound, errNotificationNotFound.Error()).WithCause(errNotificationNotFound)
	}
	if err := s.deps.Reads.MarkRead(ctx, recipient, id, time.Now().UTC()); err != nil {
		return nil, s.storeError(ctx, "mark notification as read", err)
	}
	return &notificationv1.MarkAsReadResponse{}, nil
}

// MarkAllAsRead marks every currently-unread notification visible to the
// caller as read, returning how many were newly marked (design doc 7章, the
// Web Console badge reset).
func (s *QueryServer) MarkAllAsRead(ctx context.Context, req *notificationv1.MarkAllAsReadRequest) (*notificationv1.MarkAllAsReadResponse, error) {
	recipient, err := recipientID(ctx)
	if err != nil {
		return nil, err
	}
	marked, err := s.deps.Reads.MarkAllRead(ctx, recipient, time.Now().UTC())
	if err != nil {
		return nil, s.storeError(ctx, "mark all notifications as read", err)
	}
	return &notificationv1.MarkAllAsReadResponse{MarkedCount: marked}, nil
}

// storeError maps a repository failure to a Connect status. Store details
// (addresses, SQL) go to the server log only, never to the caller.
func (s *QueryServer) storeError(ctx context.Context, op string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, "notification: request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, "notification: request timed out")
	}
	s.deps.Logger.ErrorContext(ctx, "notification-admin: store error", "op", op, "error", err)
	return connect.NewError(connect.CodeInternal, "notification: internal error")
}

// eventToProto converts one notificationrepo.EventWithRead row to the wire
// Notification message. ProjectID/PrincipalID/ReadAt are pointers because
// they are set only for the scope/read-state that uses them (Event's own doc
// comment); the proto's default zero value ("", nil timestamp) is exactly
// right for "not set", so a nil pointer needs no explicit handling below.
func eventToProto(e notificationrepo.EventWithRead) *notificationv1.Notification {
	n := &notificationv1.Notification{
		NotificationId: e.ID,
		EventType:      e.EventType,
		SourceService:  e.SourceService,
		Scope:          scopeFromName(e.Scope),
		Severity:       severityFromName(e.Severity),
		OccurTime:      timestamppb.New(e.OccurredAt),
		Payload:        e.Payload,
	}
	if e.ProjectID != nil {
		n.ProjectId = *e.ProjectID
	}
	if e.PrincipalID != nil {
		n.PrincipalId = *e.PrincipalID
	}
	if e.ReadAt != nil {
		n.ReadTime = timestamppb.New(*e.ReadAt)
	}
	return n
}

// notificationSender is the send side of a WatchNotifications stream, which
// the QueryServer and the PlatformServer each receive as their own generated
// type.
type notificationSender interface {
	Send(*notificationv1.Notification) error
}
