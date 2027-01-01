package platformevents

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/asyncbatch"
	"github.com/lon9/minerva/pkg/grpckeepalive"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// transport carries one batch to notification-worker. It is the seam that
// keeps gRPC out of the client's queueing and retry logic, and out of its
// public API. The queueing/retry side (pkg/asyncbatch) only needs
// Transport's shape, not gRPC or notification-worker's proto types, which
// stay in this file.
type transport = asyncbatch.Transport[Event]

// result is the worker's answer for one event.
type result = asyncbatch.Result

func permanent(err error) error { return asyncbatch.Permanent(err) }

func isPermanent(err error) bool { return asyncbatch.IsPermanent(err) }

// suspectError marks a failure that a resend of the same batch may never cure
// because the batch itself could be the cause. The client resends a few
// times, then splits the batch to isolate the culprit.
type suspectError = asyncbatch.SuspectError

// suspect wraps err as a suspectError. dropSingle says a batch of one that
// keeps failing this way is dropped; it is false for ResourceExhausted, which
// a lone event held up by a rate limit must keep trying against, not be
// discarded.
func suspect(err error, dropSingle bool) error {
	return asyncbatch.Suspect(err, dropSingle)
}

// Dial connects to notification-worker at target and returns a Client that
// sends Config.SourceService's events to it. Like authz.Dial it does not
// connect eagerly: grpc.NewClient dials on the first send, and an
// unreachable worker only shows up as queued events and retries, never as an
// error here.
//
// The connection is plaintext by default (the platform has no in-cluster TLS
// yet; a sender outside the cluster passes pkg/platformtls's DialOptions); pass grpc.WithPerRPCCredentials to attach the sender's ingest-audience
// access token, and grpc.WithDefaultServiceConfig with a round_robin policy
// (and a dns:/// target) to spread batches over the worker replicas. The
// Client owns the connection and closes it in Shutdown.
func Dial(target string, cfg Config, opts ...grpc.DialOption) (*Client, error) {
	if cfg.SourceService == "" {
		return nil, errors.New("platformevents: Config.SourceService is required")
	}
	dialOpts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpckeepalive.DialOption(),
	}, opts...)
	conn, err := grpc.NewClient(target, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("platformevents: dial %q: %w", target, err)
	}
	c, err := newClient(&grpcTransport{conn: conn, client: notificationv1.NewNotificationIngestServiceClient(conn)}, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// grpcTransport is the transport over NotificationIngestService.PublishEvents.
// Every gRPC and proto type stays in this file.
type grpcTransport struct {
	conn   *grpc.ClientConn
	client notificationv1.NotificationIngestServiceClient
}

func (t *grpcTransport) Send(ctx context.Context, events []Event) ([]result, error) {
	req := &notificationv1.PublishEventsRequest{Events: make([]*notificationv1.NotificationEvent, len(events))}
	for i, e := range events {
		req.Events[i] = toProto(e)
	}
	resp, err := t.client.PublishEvents(ctx, req)
	if err != nil {
		// A batch the worker calls malformed (or a worker that does not know
		// the RPC) will never succeed. Everything else, including
		// Unauthenticated and PermissionDenied, which a deploy or a token
		// refresh can clear, is resent.
		switch status.Code(err) {
		case codes.InvalidArgument, codes.Unimplemented:
			return nil, permanent(err)
		case codes.Internal:
			return nil, suspect(err, true)
		case codes.ResourceExhausted:
			return nil, suspect(err, false)
		}
		return nil, err
	}

	results := make([]result, len(resp.Results))
	for i, r := range resp.Results {
		if i < len(events) && r.NotificationEventId != events[i].ID {
			return nil, fmt.Errorf("worker answered for event %q at position %d, sent %q", r.NotificationEventId, i, events[i].ID)
		}
		switch r.Status {
		case notificationv1.EventStatus_EVENT_STATUS_ACCEPTED:
			results[i] = result{Accepted: true}
		case notificationv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION:
			results[i] = result{Reason: r.Reason}
		default:
			return nil, fmt.Errorf("worker returned status %s for event %q", r.Status, r.NotificationEventId)
		}
	}
	return results, nil
}

func (t *grpcTransport) Close() error { return t.conn.Close() }

// toProto converts e for the wire. source_service is not set: notification-worker
// determines it from the authenticated connection, not from the request.
func toProto(e Event) *notificationv1.NotificationEvent {
	return &notificationv1.NotificationEvent{
		NotificationEventId: e.ID,
		EventType:           e.EventType,
		Scope:               scopeToProto(e.Scope),
		ProjectId:           e.ProjectID,
		PrincipalId:         e.PrincipalID,
		OccurTime:           timestamppb.New(e.OccurredAt),
		Payload:             e.Payload,
		Severity:            severityToProto(e.Severity),
	}
}

func scopeToProto(s Scope) notificationv1.Scope {
	switch s {
	case ScopePrincipal:
		return notificationv1.Scope_SCOPE_PRINCIPAL
	case ScopeProject:
		return notificationv1.Scope_SCOPE_PROJECT
	case ScopeGlobal:
		return notificationv1.Scope_SCOPE_GLOBAL
	case ScopeOperator:
		return notificationv1.Scope_SCOPE_OPERATOR
	}
	return notificationv1.Scope_SCOPE_UNSPECIFIED
}

func severityToProto(s Severity) notificationv1.Severity {
	switch s {
	case SeverityInfo:
		return notificationv1.Severity_SEVERITY_INFO
	case SeverityWarning:
		return notificationv1.Severity_SEVERITY_WARNING
	case SeverityError:
		return notificationv1.Severity_SEVERITY_ERROR
	}
	return notificationv1.Severity_SEVERITY_UNSPECIFIED
}
