package auditlog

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
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// transport carries one batch to the writer. It is the seam that keeps gRPC
// out of the client's queueing and retry logic, and out of its public API.
// The queueing/retry side (pkg/asyncbatch) only needs Transport's shape, not
// gRPC or audit-writer's proto types, which stay in this file.
type transport = asyncbatch.Transport[Event]

// result is the writer's answer for one event.
type result = asyncbatch.Result

// permanent wraps err so that the client drops the batch instead of retrying.
func permanent(err error) error { return asyncbatch.Permanent(err) }

// suspect wraps err as a suspectError. dropSingle says a batch of one that
// keeps failing this way is dropped; it is false for ResourceExhausted, which
// is also the writer's rate-limit answer: a lone event held up by a rate
// limit must keep trying, not be discarded.
func suspect(err error, dropSingle bool) error {
	return asyncbatch.Suspect(err, dropSingle)
}

// Dial connects to audit-writer at target and returns a Client that sends
// Config.SourceService's events to it. Like authz.Dial it does not connect
// eagerly: grpc.NewClient dials on the first send, and an unreachable writer
// only shows up as queued events and retries, never as an error here.
//
// The connection is plaintext by default (the platform has no in-cluster TLS
// yet, audit-log-design.md 3.1節); pass grpc.WithPerRPCCredentials to attach the
// sender's ingest-audience access token, and grpc.WithDefaultServiceConfig with
// a round_robin policy (and a dns:/// target) to spread batches over the writer
// replicas. The Client owns the connection and closes it in Shutdown.
func Dial(target string, cfg Config, opts ...grpc.DialOption) (*Client, error) {
	if cfg.SourceService == "" {
		return nil, errors.New("auditlog: Config.SourceService is required")
	}
	dialOpts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpckeepalive.DialOption(),
	}, opts...)
	conn, err := grpc.NewClient(target, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("auditlog: dial %q: %w", target, err)
	}
	c, err := newClient(&grpcTransport{conn: conn, client: auditv1.NewAuditIngestServiceClient(conn), source: cfg.SourceService}, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// grpcTransport is the transport over AuditIngestService.RecordEvents. Every
// gRPC and proto type stays in this file.
type grpcTransport struct {
	conn   *grpc.ClientConn
	client auditv1.AuditIngestServiceClient
	source string
}

func (t *grpcTransport) Send(ctx context.Context, events []Event) ([]result, error) {
	req := &auditv1.RecordEventsRequest{Events: make([]*auditv1.AuditEvent, len(events))}
	for i, e := range events {
		req.Events[i] = toProto(e, t.source)
	}
	resp, err := t.client.RecordEvents(ctx, req)
	if err != nil {
		// A batch the writer calls malformed (or a writer that does not know the
		// RPC) will never succeed. Everything else, including Unauthenticated and
		// PermissionDenied, which a deploy or a token refresh can clear, is resent.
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
		if i < len(events) && r.AuditEventId != events[i].ID {
			return nil, fmt.Errorf("writer answered for event %q at position %d, sent %q", r.AuditEventId, i, events[i].ID)
		}
		switch r.Status {
		case auditv1.EventStatus_EVENT_STATUS_ACCEPTED:
			results[i] = result{Accepted: true}
		case auditv1.EventStatus_EVENT_STATUS_REJECTED_VALIDATION:
			results[i] = result{Reason: r.Reason}
		default:
			return nil, fmt.Errorf("writer returned status %s for event %q", r.Status, r.AuditEventId)
		}
	}
	return results, nil
}

func (t *grpcTransport) Close() error { return t.conn.Close() }

// toProto converts e for the wire. recorded_at is left unset: the writer assigns
// it. An Outcome or ActorType the client does not know maps to UNSPECIFIED, which
// the writer rejects (and the client counts), rather than being guessed at.
func toProto(e Event, source string) *auditv1.AuditEvent {
	return &auditv1.AuditEvent{
		AuditEventId:  e.ID,
		ProjectId:     e.ProjectID,
		OccurTime:     timestamppb.New(e.OccurredAt),
		ActorType:     actorTypeToProto(e.ActorType),
		ActorId:       e.ActorID,
		Action:        e.Action,
		ResourceType:  e.ResourceType,
		ResourceId:    e.ResourceID,
		Outcome:       outcomeToProto(e.Outcome),
		SourceService: source,
		TraceId:       e.TraceID,
		RequestId:     e.RequestID,
		Metadata:      e.Metadata,
	}
}

func outcomeToProto(o Outcome) auditv1.Outcome {
	switch o {
	case OutcomeSuccess:
		return auditv1.Outcome_OUTCOME_SUCCESS
	case OutcomeDenied:
		return auditv1.Outcome_OUTCOME_DENIED
	case OutcomeError:
		return auditv1.Outcome_OUTCOME_ERROR
	}
	return auditv1.Outcome_OUTCOME_UNSPECIFIED
}

func actorTypeToProto(a ActorType) auditv1.ActorType {
	switch a {
	case ActorUser:
		return auditv1.ActorType_ACTOR_TYPE_USER
	case ActorServiceAccount:
		return auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT
	case ActorOperator:
		return auditv1.ActorType_ACTOR_TYPE_OPERATOR
	}
	return auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED
}
