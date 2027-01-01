package pubsub

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/resourcestatus"
	"github.com/lon9/minerva/pkg/taskowner"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/proto/paas/pubsub/v1/pubsubv1connect"
)

// Server implements pubsubv1connect.PubSubServiceHandler.
type Server struct {
	ops    Ops
	authz  permcheck.Checker
	audit  auditor
	logger *slog.Logger
	// tasks checks the task_id of a create; nil refuses one.
	tasks taskowner.Checker
}

var _ pubsubv1connect.PubSubServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent
// UDS first, direct IAM Authz as fallback, ADR-0012).
func NewServer(ops Ops, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// WithTaskChecker lets Topics and Subscriptions be created for a Task
// (ADR-0157). A nil checker refuses a task_id.
func WithTaskChecker(checker taskowner.Checker) ServerOption {
	return func(s *Server) { s.tasks = checker }
}

// requirePermission denies unless the caller holds permissionKey on projectID.
// Authorisation is always on the request's project_id, before the service
// looks at any id, so an unauthorised caller learns nothing about which exist.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "pubsub", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit.rec))
}

func (s *Server) CreateTopic(ctx context.Context, req *pubsubv1.CreateTopicRequest) (*pubsubv1.Topic, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTopicCreate); err != nil {
		return nil, err
	}
	taskID := req.GetTaskId()
	// What a Task owns is deleted without anyone asking again, so creating it
	// needs the permission to delete it (ADR-0157).
	if taskID != "" {
		if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTopicDelete); err != nil {
			return nil, err
		}
	}
	in := CreateTopicInput{
		TaskID:           taskID,
		ProjectID:        req.GetProjectId(),
		Name:             req.GetName(),
		RetentionSeconds: req.GetRetentionSeconds(),
		MaxBytes:         req.GetMaxBytes(),
		MaxMsgBytes:      req.GetMaxMsgBytes(),
		Labels:           req.GetLabels(),
	}
	t, err := taskowner.Create(ctx, s.tasks, in.ProjectID, taskID,
		func() (pubsubrepo.Topic, error) { return s.ops.CreateTopic(ctx, in) },
		func(ctx context.Context, t pubsubrepo.Topic) error {
			_, err := s.ops.DeleteTopic(ctx, t.ProjectID, t.ID)
			return err
		})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, req.GetProjectId(), auditActionTopicCreate, auditResourceTopic, t.ID, auditMetadata(map[string]string{"name": t.Name}))
	return topicToProto(t), nil
}

func (s *Server) GetTopic(ctx context.Context, req *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTopicRead); err != nil {
		return nil, err
	}
	t, err := s.ops.GetTopic(ctx, req.GetProjectId(), req.GetTopicId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return topicToProto(t), nil
}

func (s *Server) ListTopics(ctx context.Context, req *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTopicRead); err != nil {
		return nil, err
	}
	topics, next, err := s.ops.ListTopics(ctx, req.GetProjectId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*pubsubv1.Topic, len(topics))
	for i, t := range topics {
		out[i] = topicToProto(t)
	}
	return &pubsubv1.ListTopicsResponse{Topics: out, NextPageToken: next}, nil
}

func (s *Server) UpdateTopic(ctx context.Context, req *pubsubv1.UpdateTopicRequest) (*pubsubv1.Topic, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTopicUpdate); err != nil {
		return nil, err
	}
	t, err := s.ops.UpdateTopic(ctx, UpdateTopicInput{
		ProjectID:  req.GetProjectId(),
		TopicID:    req.GetTopicId(),
		Resource:   req.GetResource(),
		UpdateMask: req.GetUpdateMask(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, req.GetProjectId(), auditActionTopicUpdate, auditResourceTopic, t.ID, auditMetadata(map[string]string{
		"name": t.Name, "changed_fields": changedFields(req.GetUpdateMask().GetPaths()),
	}))
	return topicToProto(t), nil
}

func (s *Server) DeleteTopic(ctx context.Context, req *pubsubv1.DeleteTopicRequest) (*pubsubv1.DeleteTopicResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionTopicDelete); err != nil {
		return nil, err
	}
	t, err := s.ops.DeleteTopic(ctx, req.GetProjectId(), req.GetTopicId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, req.GetProjectId(), auditActionTopicDelete, auditResourceTopic, t.ID, auditMetadata(map[string]string{"name": t.Name}))
	return &pubsubv1.DeleteTopicResponse{Topic: topicToProto(t)}, nil
}

func (s *Server) CreateSubscription(ctx context.Context, req *pubsubv1.CreateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSubscriptionCreate); err != nil {
		return nil, err
	}
	taskID := req.GetTaskId()
	if taskID != "" {
		if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSubscriptionDelete); err != nil {
			return nil, err
		}
	}
	in := CreateSubscriptionInput{
		TaskID:         taskID,
		ProjectID:      req.GetProjectId(),
		TopicID:        req.GetTopicId(),
		Name:           req.GetName(),
		AckWaitSeconds: req.GetAckWaitSeconds(),
		MaxDeliver:     req.GetMaxDeliver(),
		StartFrom:      startFromFromProto(req.GetStartFrom()),
		Labels:         req.GetLabels(),
	}
	sub, err := taskowner.Create(ctx, s.tasks, in.ProjectID, taskID,
		func() (pubsubrepo.Subscription, error) { return s.ops.CreateSubscription(ctx, in) },
		func(ctx context.Context, sub pubsubrepo.Subscription) error {
			_, err := s.ops.DeleteSubscription(ctx, sub.ProjectID, sub.ID)
			return err
		})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, req.GetProjectId(), auditActionSubscriptionCreate, auditResourceSubscription, sub.ID, auditMetadata(map[string]string{"name": sub.Name, "topic_id": sub.TopicID}))
	return subscriptionToProto(sub), nil
}

func (s *Server) GetSubscription(ctx context.Context, req *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSubscriptionRead); err != nil {
		return nil, err
	}
	sub, err := s.ops.GetSubscription(ctx, req.GetProjectId(), req.GetSubscriptionId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return subscriptionToProto(sub), nil
}

func (s *Server) ListSubscriptions(ctx context.Context, req *pubsubv1.ListSubscriptionsRequest) (*pubsubv1.ListSubscriptionsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSubscriptionRead); err != nil {
		return nil, err
	}
	subs, next, err := s.ops.ListSubscriptions(ctx, req.GetProjectId(), req.GetTopicId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*pubsubv1.Subscription, len(subs))
	for i, sub := range subs {
		out[i] = subscriptionToProto(sub)
	}
	return &pubsubv1.ListSubscriptionsResponse{Subscriptions: out, NextPageToken: next}, nil
}

func (s *Server) UpdateSubscription(ctx context.Context, req *pubsubv1.UpdateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSubscriptionUpdate); err != nil {
		return nil, err
	}
	sub, err := s.ops.UpdateSubscription(ctx, UpdateSubscriptionInput{
		ProjectID:      req.GetProjectId(),
		SubscriptionID: req.GetSubscriptionId(),
		Resource:       req.GetResource(),
		UpdateMask:     req.GetUpdateMask(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, req.GetProjectId(), auditActionSubscriptionUpdate, auditResourceSubscription, sub.ID, auditMetadata(map[string]string{
		"name": sub.Name, "topic_id": sub.TopicID, "changed_fields": changedFields(req.GetUpdateMask().GetPaths()),
	}))
	return subscriptionToProto(sub), nil
}

// changedFields renders a mask's paths, sorted, for an audit event.
func changedFields(paths []string) string {
	sorted := slices.Clone(paths)
	slices.Sort(sorted)
	return strings.Join(slices.Compact(sorted), ",")
}

func (s *Server) DeleteSubscription(ctx context.Context, req *pubsubv1.DeleteSubscriptionRequest) (*pubsubv1.DeleteSubscriptionResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionSubscriptionDelete); err != nil {
		return nil, err
	}
	sub, err := s.ops.DeleteSubscription(ctx, req.GetProjectId(), req.GetSubscriptionId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, req.GetProjectId(), auditActionSubscriptionDelete, auditResourceSubscription, sub.ID, auditMetadata(map[string]string{"name": sub.Name, "topic_id": sub.TopicID}))
	return &pubsubv1.DeleteSubscriptionResponse{Subscription: subscriptionToProto(sub)}, nil
}

func (s *Server) IssueCredentials(ctx context.Context, req *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error) {
	// The permission follows the kind of credential asked for, so a grant to
	// consume never carries the right to publish (and vice versa).
	var permission string
	switch req.GetRole() {
	case pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER:
		permission = PermissionCredentialsIssuePublisher
	case pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER:
		permission = PermissionCredentialsIssueSubscriber
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "pubsub: role must be PUBLISHER or SUBSCRIBER")
	}
	if err := s.requirePermission(ctx, req.GetProjectId(), permission); err != nil {
		return nil, err
	}
	cred, err := s.ops.IssueCredentials(ctx, IssueInput{
		ProjectID:      req.GetProjectId(),
		Role:           roleFromProto(req.GetRole()),
		TopicID:        req.GetTopicId(),
		SubscriptionID: req.GetSubscriptionId(),
		UserPublicKey:  req.GetUserPublicKey(),
		TTL:            time.Duration(req.GetTtlSeconds()) * time.Second,
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	// The JWT itself is a bearer secret and never enters the audit log.
	s.audit.record(ctx, req.GetProjectId(), auditActionCredentialsIssue, auditResourceCredential, req.GetUserPublicKey(), auditMetadata(map[string]string{
		"role": roleFromProto(req.GetRole()), "topic_id": req.GetTopicId(), "subscription_id": req.GetSubscriptionId(),
	}))
	return &pubsubv1.IssueCredentialsResponse{
		UserJwt:    cred.JWT,
		ServerUrl:  cred.ServerURL,
		ExpireTime: timestamppb.New(cred.ExpiresAt),
	}, nil
}

func (s *Server) RevokeCredentials(ctx context.Context, req *pubsubv1.RevokeCredentialsRequest) (*pubsubv1.RevokeCredentialsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCredentialsRevoke); err != nil {
		return nil, err
	}
	if err := s.ops.RevokeCredentials(ctx, req.GetProjectId(), req.GetUserPublicKey()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, req.GetProjectId(), auditActionCredentialsRevoke, auditResourceCredential, req.GetUserPublicKey(), "")
	return &pubsubv1.RevokeCredentialsResponse{}, nil
}

func (s *Server) GetUsage(ctx context.Context, req *pubsubv1.GetUsageRequest) (*pubsubv1.GetUsageResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionUsageRead); err != nil {
		return nil, err
	}
	u, err := s.ops.GetUsage(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &pubsubv1.GetUsageResponse{
		RetainedBytes:    u.RetainedBytes,
		RetainedMessages: u.RetainedMessages,
		Connections:      u.Connections,
		SampleTime:       timestamppb.New(u.SampleTime),
	}, nil
}

func (s *Server) GetLimits(ctx context.Context, req *pubsubv1.GetLimitsRequest) (*pubsubv1.GetLimitsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionUsageRead); err != nil {
		return nil, err
	}
	limits, err := s.ops.GetLimits(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*commonv1.ResourceLimit, 0, len(limits))
	for _, l := range limits {
		out = append(out, &commonv1.ResourceLimit{Resource: l.Resource, Limit: int32(l.Limit), Used: int32(l.Used)})
	}
	return &pubsubv1.GetLimitsResponse{Limits: out}, nil
}

func (s *Server) PublishMessage(ctx context.Context, req *pubsubv1.PublishMessageRequest) (*pubsubv1.PublishMessageResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionMessagePublish); err != nil {
		return nil, err
	}
	seq, err := s.ops.PublishMessage(ctx, PublishInput{
		ProjectID: req.GetProjectId(),
		TopicID:   req.GetTopicId(),
		Data:      req.GetData(),
		RequestID: req.GetRequestId(),
		Headers:   req.GetHeaders(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	// The payload is tenant data and stays out of the audit trail.
	s.audit.record(ctx, req.GetProjectId(), auditActionMessagePublish, auditResourceTopic, req.GetTopicId(), auditMetadata(map[string]string{"sequence": strconv.FormatUint(seq, 10)}))
	return &pubsubv1.PublishMessageResponse{Sequence: seq}, nil
}

func (s *Server) PeekMessages(ctx context.Context, req *pubsubv1.PeekMessagesRequest) (*pubsubv1.PeekMessagesResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionMessagePeek); err != nil {
		return nil, err
	}
	res, err := s.ops.PeekMessages(ctx, PeekInput{
		ProjectID:      req.GetProjectId(),
		TopicID:        req.GetTopicId(),
		SubscriptionID: req.GetSubscriptionId(),
		StartSequence:  req.GetStartSequence(),
		Limit:          int(req.GetLimit()),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*pubsubv1.TopicMessage, len(res.Messages))
	for i, m := range res.Messages {
		out[i] = &pubsubv1.TopicMessage{
			Sequence:    m.Sequence,
			Data:        m.Data,
			Headers:     m.Headers,
			PublishTime: timestamppb.New(m.PublishedAt),
		}
	}
	return &pubsubv1.PeekMessagesResponse{Messages: out, AckFloorSequence: res.AckFloor}, nil
}

func (s *Server) connectError(ctx context.Context, err error) error {
	return mapError(ctx, s.logger, err)
}

// mapError maps service errors to Connect codes. The text of an unexpected
// error is logged server-side and never returned to the caller.
func mapError(ctx context.Context, logger *slog.Logger, err error) error {
	if refused := taskowner.ConnectError(err); refused != nil {
		return refused
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument), errors.Is(err, etag.ErrRequired):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrNameTaken):
		return connect.NewError(connect.CodeAlreadyExists, err.Error()).WithCause(err)
	case errors.Is(err, ErrNotActive), errors.Is(err, fieldmask.ErrImmutable):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	case errors.Is(err, ErrSuspended):
		return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	case errors.Is(err, ErrQuotaExceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err), connecterr.ReasonQuotaExceeded)
	case natsUnreachable(err):
		return connecterr.Unavailable(ctx, logger, "pubsub", err)
	default:
		return connecterr.Internal(ctx, logger, "pubsub", err)
	}
}

// natsUnreachable reports whether the Tenant NATS could not be reached or did not answer, which
// the caller may retry. An account admin connection fails with these rather than a net.Error.
func natsUnreachable(err error) bool {
	for _, target := range []error{
		nats.ErrNoServers, nats.ErrConnectionClosed, nats.ErrDisconnected, nats.ErrTimeout,
		nats.ErrNoResponders, jetstream.ErrNoStreamResponse,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// statusToProto maps the stored state to the common status (ADR-0136). A
// PENDING resource the convergence loop has already failed on is IN_PROGRESS
// with reason Retrying, so a Topic that does not progress says so; the raw
// backend error stays in the logs, not in the tenant-facing message.
func statusToProto(state string, failureCount int) *commonv1.ResourceStatus {
	switch state {
	case "ACTIVE":
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active", "")
	case "DELETING":
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting", "")
	case "DELETED":
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETED, "Deleted", "")
	case "PENDING":
		if failureCount > 0 {
			return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Retrying",
				fmt.Sprintf("the messaging backend did not accept the change yet (%d failed attempts); it is retried automatically", failureCount))
		}
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Pending", "")
	}
	return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_UNSPECIFIED, "Unknown", "")
}

func startFromFromProto(s pubsubv1.StartFrom) string {
	switch s {
	case pubsubv1.StartFrom_START_FROM_ALL:
		return "ALL"
	case pubsubv1.StartFrom_START_FROM_NEW:
		return "NEW"
	default:
		return ""
	}
}

func startFromToProto(s string) pubsubv1.StartFrom {
	switch s {
	case "ALL":
		return pubsubv1.StartFrom_START_FROM_ALL
	case "NEW":
		return pubsubv1.StartFrom_START_FROM_NEW
	default:
		return pubsubv1.StartFrom_START_FROM_UNSPECIFIED
	}
}

func roleFromProto(r pubsubv1.CredentialRole) string {
	switch r {
	case pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER:
		return "PUBLISHER"
	case pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER:
		return "SUBSCRIBER"
	default:
		return ""
	}
}

func topicToProto(t pubsubrepo.Topic) *pubsubv1.Topic {
	return &pubsubv1.Topic{
		TaskId:           t.TaskID,
		TopicId:          t.ID,
		ProjectId:        t.ProjectID,
		Name:             t.Name,
		RetentionSeconds: t.RetentionSeconds,
		MaxBytes:         t.MaxBytes,
		MaxMsgBytes:      t.MaxMsgBytes,
		Status:           statusToProto(t.State, t.FailureCount),
		CreateTime:       timestamppb.New(t.CreatedAt),
		Etag:             etag.FromTime(t.UpdatedAt),
		Labels:           t.Labels,
	}
}

func subscriptionToProto(s pubsubrepo.Subscription) *pubsubv1.Subscription {
	return &pubsubv1.Subscription{
		TaskId:         s.TaskID,
		SubscriptionId: s.ID,
		ProjectId:      s.ProjectID,
		TopicId:        s.TopicID,
		Name:           s.Name,
		AckWaitSeconds: s.AckWaitSeconds,
		MaxDeliver:     s.MaxDeliver,
		StartFrom:      startFromToProto(s.StartFrom),
		Status:         statusToProto(s.State, s.FailureCount),
		CreateTime:     timestamppb.New(s.CreatedAt),
		Etag:           etag.FromTime(s.UpdatedAt),
		Labels:         s.Labels,
	}
}
