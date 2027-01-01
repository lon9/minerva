package pubsub_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/taskowner"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/pubsub"
)

const (
	testProject = "11111111-1111-1111-1111-111111111111"
	testTopic   = "22222222-2222-2222-2222-222222222222"
	testSub     = "33333333-3333-3333-3333-333333333333"
	testUserKey = "UABC"
)

// fakeOps records the calls the Connect handler forwards.
type fakeOps struct {
	topic pubsubrepo.Topic
	sub   pubsubrepo.Subscription
	err   error

	calls          int
	gotCreateTopic pubsub.CreateTopicInput
	gotCreateSub   pubsub.CreateSubscriptionInput
	gotIssue       pubsub.IssueInput
	gotProject     string
	gotPublish     pubsub.PublishInput
	gotPeek        pubsub.PeekInput
	gotID          string
	gotTopicFilter string
	gotNameFilter  string
	gotUpdateTopic pubsub.UpdateTopicInput
	gotUpdateSub   pubsub.UpdateSubscriptionInput
	gotPageSize    int
	gotPageToken   string
}

func (f *fakeOps) CreateTopic(_ context.Context, in pubsub.CreateTopicInput) (pubsubrepo.Topic, error) {
	f.calls++
	f.gotCreateTopic = in
	return f.topic, f.err
}

func (f *fakeOps) GetTopic(_ context.Context, projectID, id string) (pubsubrepo.Topic, error) {
	f.calls++
	f.gotProject, f.gotID = projectID, id
	return f.topic, f.err
}

func (f *fakeOps) ListTopics(_ context.Context, projectID, name string, pageSize int, pageToken string) ([]pubsubrepo.Topic, string, error) {
	f.calls++
	f.gotProject, f.gotNameFilter, f.gotPageSize, f.gotPageToken = projectID, name, pageSize, pageToken
	return []pubsubrepo.Topic{f.topic}, "next", f.err
}

func (f *fakeOps) DeleteTopic(_ context.Context, projectID, id string) (pubsubrepo.Topic, error) {
	f.calls++
	f.gotProject, f.gotID = projectID, id
	return f.topic, f.err
}

func (f *fakeOps) CreateSubscription(_ context.Context, in pubsub.CreateSubscriptionInput) (pubsubrepo.Subscription, error) {
	f.calls++
	f.gotCreateSub = in
	return f.sub, f.err
}

func (f *fakeOps) GetSubscription(_ context.Context, projectID, id string) (pubsubrepo.Subscription, error) {
	f.calls++
	f.gotProject, f.gotID = projectID, id
	return f.sub, f.err
}

func (f *fakeOps) UpdateTopic(_ context.Context, in pubsub.UpdateTopicInput) (pubsubrepo.Topic, error) {
	f.calls++
	f.gotUpdateTopic = in
	return f.topic, f.err
}

func (f *fakeOps) UpdateSubscription(_ context.Context, in pubsub.UpdateSubscriptionInput) (pubsubrepo.Subscription, error) {
	f.calls++
	f.gotUpdateSub = in
	return f.sub, f.err
}

func (f *fakeOps) ListSubscriptions(_ context.Context, projectID, topicID, name string, pageSize int, pageToken string) ([]pubsubrepo.Subscription, string, error) {
	f.calls++
	f.gotProject, f.gotTopicFilter, f.gotNameFilter, f.gotPageSize, f.gotPageToken = projectID, topicID, name, pageSize, pageToken
	return []pubsubrepo.Subscription{f.sub}, "next", f.err
}

func (f *fakeOps) DeleteSubscription(_ context.Context, projectID, id string) (pubsubrepo.Subscription, error) {
	f.calls++
	f.gotProject, f.gotID = projectID, id
	return f.sub, f.err
}

func (f *fakeOps) IssueCredentials(_ context.Context, in pubsub.IssueInput) (pubsub.Credentials, error) {
	f.calls++
	f.gotIssue = in
	return pubsub.Credentials{JWT: "jwt", ServerURL: "tls://nats.example.test:4222", ExpiresAt: time.Unix(9000, 0)}, f.err
}

func (f *fakeOps) RevokeCredentials(_ context.Context, projectID, userPublicKey string) error {
	f.calls++
	f.gotProject, f.gotID = projectID, userPublicKey
	return f.err
}

func (f *fakeOps) GetUsage(_ context.Context, projectID string) (pubsub.Usage, error) {
	f.calls++
	f.gotProject = projectID
	return pubsub.Usage{RetainedBytes: 10, RetainedMessages: 3, Connections: 2, SampleTime: time.Unix(8000, 0)}, f.err
}

func (f *fakeOps) GetLimits(_ context.Context, projectID string) ([]pubsub.ResourceLimit, error) {
	f.calls++
	f.gotProject = projectID
	return []pubsub.ResourceLimit{{Resource: "topics", Limit: 20, Used: 3}, {Resource: "subscriptions", Limit: 100, Used: 7}}, f.err
}

func (f *fakeOps) PublishMessage(_ context.Context, in pubsub.PublishInput) (uint64, error) {
	f.calls++
	f.gotProject = in.ProjectID
	f.gotPublish = in
	return 9, f.err
}

func (f *fakeOps) PeekMessages(_ context.Context, in pubsub.PeekInput) (pubsub.PeekResult, error) {
	f.calls++
	f.gotProject = in.ProjectID
	f.gotPeek = in
	return pubsub.PeekResult{
		AckFloor: 4,
		Messages: []pubsub.Message{{Sequence: 5, Data: []byte("body"), Headers: map[string]string{"k": "v"}, PublishedAt: time.Unix(9000, 0)}},
	}, f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleTopic() pubsubrepo.Topic {
	return pubsubrepo.Topic{
		ID: testTopic, ProjectID: testProject, Name: "orders",
		RetentionSeconds: 3600, MaxBytes: 1 << 20, MaxMsgBytes: 1 << 10,
		State: "ACTIVE", CreatedAt: time.Unix(7000, 0),
	}
}

func sampleSub() pubsubrepo.Subscription {
	return pubsubrepo.Subscription{
		ID: testSub, ProjectID: testProject, TopicID: testTopic, Name: "billing",
		AckWaitSeconds: 30, MaxDeliver: 5, StartFrom: "NEW",
		State: "PENDING", CreatedAt: time.Unix(7100, 0),
	}
}

func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*pubsub.Server) error
	}{
		{"CreateTopic", "pubsub.topics.create", func(s *pubsub.Server) error {
			_, err := s.CreateTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.CreateTopicRequest{ProjectId: testProject, Name: "orders"})))
			return err
		}},
		{"GetTopic", "pubsub.topics.read", func(s *pubsub.Server) error {
			_, err := s.GetTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.GetTopicRequest{ProjectId: testProject})))
			return err
		}},
		{"ListTopics", "pubsub.topics.read", func(s *pubsub.Server) error {
			_, err := s.ListTopics(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.ListTopicsRequest{ProjectId: testProject})))
			return err
		}},
		{"UpdateTopic", "pubsub.topics.update", func(s *pubsub.Server) error {
			_, err := s.UpdateTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.UpdateTopicRequest{ProjectId: testProject, TopicId: testTopic})))
			return err
		}},
		{"UpdateSubscription", "pubsub.subscriptions.update", func(s *pubsub.Server) error {
			_, err := s.UpdateSubscription(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.UpdateSubscriptionRequest{ProjectId: testProject, SubscriptionId: testSub})))
			return err
		}},
		{"DeleteTopic", "pubsub.topics.delete", func(s *pubsub.Server) error {
			_, err := s.DeleteTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.DeleteTopicRequest{ProjectId: testProject})))
			return err
		}},
		{"CreateSubscription", "pubsub.subscriptions.create", func(s *pubsub.Server) error {
			_, err := s.CreateSubscription(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.CreateSubscriptionRequest{ProjectId: testProject})))
			return err
		}},
		{"GetSubscription", "pubsub.subscriptions.read", func(s *pubsub.Server) error {
			_, err := s.GetSubscription(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.GetSubscriptionRequest{ProjectId: testProject})))
			return err
		}},
		{"ListSubscriptions", "pubsub.subscriptions.read", func(s *pubsub.Server) error {
			_, err := s.ListSubscriptions(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.ListSubscriptionsRequest{ProjectId: testProject})))
			return err
		}},
		{"DeleteSubscription", "pubsub.subscriptions.delete", func(s *pubsub.Server) error {
			_, err := s.DeleteSubscription(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.DeleteSubscriptionRequest{ProjectId: testProject})))
			return err
		}},
		{"IssueCredentials (publisher)", "pubsub.credentials.issuePublisher", func(s *pubsub.Server) error {
			_, err := s.IssueCredentials(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.IssueCredentialsRequest{
				ProjectId: testProject, Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER,
			})))
			return err
		}},
		{"IssueCredentials (subscriber)", "pubsub.credentials.issueSubscriber", func(s *pubsub.Server) error {
			_, err := s.IssueCredentials(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.IssueCredentialsRequest{
				ProjectId: testProject, Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER,
			})))
			return err
		}},
		{"RevokeCredentials", "pubsub.credentials.revoke", func(s *pubsub.Server) error {
			_, err := s.RevokeCredentials(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.RevokeCredentialsRequest{ProjectId: testProject})))
			return err
		}},
		{"PublishMessage", "pubsub.messages.publish", func(s *pubsub.Server) error {
			_, err := s.PublishMessage(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.PublishMessageRequest{ProjectId: testProject, TopicId: testTopic, Data: []byte("x")})))
			return err
		}},
		{"PeekMessages", "pubsub.messages.peek", func(s *pubsub.Server) error {
			_, err := s.PeekMessages(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.PeekMessagesRequest{ProjectId: testProject, TopicId: testTopic})))
			return err
		}},
		{"GetUsage", "pubsub.usage.read", func(s *pubsub.Server) error {
			_, err := s.GetUsage(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.GetUsageRequest{ProjectId: testProject})))
			return err
		}},
		{"GetLimits", "pubsub.usage.read", func(s *pubsub.Server) error {
			_, err := s.GetLimits(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.GetLimitsRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeOps{topic: sampleTopic(), sub: sampleSub()}
			authz := authztest.NewDenyAllPermissionChecker()

			// Act
			err := tc.call(pubsub.NewServer(ops, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
			require.Zero(t, ops.calls, "the service must not be reached when permission is denied")
		})
	}
}

func TestServer_FailsClosedWhenPermissionCheckErrors(t *testing.T) {
	// Arrange
	ops := &fakeOps{topic: sampleTopic()}
	authz := &authztest.FakePermissionChecker{Err: errors.New("authz down")}

	// Act
	_, err := pubsub.NewServer(ops, authz).GetTopic(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.GetTopicRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_RejectsRequestsWithoutAnIdentifiableCaller(t *testing.T) {
	// Arrange
	ops := &fakeOps{topic: sampleTopic()}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetTopic(connecttest.WithRequest(t, context.Background(), &pubsubv1.GetTopicRequest{ProjectId: testProject}))

	// Assert
	require.Error(t, err)
	require.Zero(t, ops.calls)
}

func TestServer_CreateTopic_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeOps{topic: sampleTopic()}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateTopic(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.CreateTopicRequest{
		ProjectId: testProject, Name: "orders", RetentionSeconds: 3600, MaxBytes: 1 << 20, MaxMsgBytes: 1 << 10,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, pubsub.CreateTopicInput{
		ProjectID: testProject, Name: "orders", RetentionSeconds: 3600, MaxBytes: 1 << 20, MaxMsgBytes: 1 << 10,
	}, ops.gotCreateTopic)
	require.Equal(t, testTopic, resp.GetTopicId())
	require.Equal(t, "orders", resp.GetName())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, resp.GetStatus().GetPhase())
	require.Equal(t, int64(7000), resp.GetCreateTime().GetSeconds())
}

func TestServer_CreateSubscription_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeOps{sub: sampleSub()}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateSubscription(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.CreateSubscriptionRequest{
		ProjectId: testProject, TopicId: testTopic, Name: "billing", AckWaitSeconds: 30, MaxDeliver: 5,
		StartFrom: pubsubv1.StartFrom_START_FROM_NEW,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, pubsub.CreateSubscriptionInput{
		ProjectID: testProject, TopicID: testTopic, Name: "billing", AckWaitSeconds: 30, MaxDeliver: 5, StartFrom: "NEW",
	}, ops.gotCreateSub)
	require.Equal(t, pubsubv1.StartFrom_START_FROM_NEW, resp.GetStartFrom())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resp.GetStatus().GetPhase())
	require.Equal(t, testTopic, resp.GetTopicId())
}

func TestServer_ListTopics_ForwardsPagingAndReturnsNextToken(t *testing.T) {
	// Arrange
	ops := &fakeOps{topic: sampleTopic()}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListTopics(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.ListTopicsRequest{
		ProjectId: testProject, PageSize: 7, PageToken: "tok",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 7, ops.gotPageSize)
	require.Equal(t, "tok", ops.gotPageToken)
	require.Len(t, resp.GetTopics(), 1)
	require.Equal(t, "next", resp.GetNextPageToken())
}

func TestServer_IssueCredentials_MapsTargetAndRole(t *testing.T) {
	cases := []struct {
		name string
		req  *pubsubv1.IssueCredentialsRequest
		want pubsub.IssueInput
	}{
		{
			name: "publisher on a topic",
			req: &pubsubv1.IssueCredentialsRequest{
				ProjectId: testProject, Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER,
				Target: &pubsubv1.IssueCredentialsRequest_TopicId{TopicId: testTopic}, UserPublicKey: testUserKey, TtlSeconds: 600,
			},
			want: pubsub.IssueInput{ProjectID: testProject, Role: "PUBLISHER", TopicID: testTopic, UserPublicKey: testUserKey, TTL: 10 * time.Minute},
		},
		{
			name: "subscriber on a subscription",
			req: &pubsubv1.IssueCredentialsRequest{
				ProjectId: testProject, Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER,
				Target: &pubsubv1.IssueCredentialsRequest_SubscriptionId{SubscriptionId: testSub}, UserPublicKey: testUserKey,
			},
			want: pubsub.IssueInput{ProjectID: testProject, Role: "SUBSCRIBER", SubscriptionID: testSub, UserPublicKey: testUserKey},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeOps{}
			s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

			// Act
			resp, err := s.IssueCredentials(connecttest.WithRequest(t, context.Background(), withCaller(tc.req)))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.want, ops.gotIssue)
			require.Equal(t, "jwt", resp.GetUserJwt())
			require.Equal(t, "tls://nats.example.test:4222", resp.GetServerUrl())
			require.Equal(t, int64(9000), resp.GetExpireTime().GetSeconds())
		})
	}
}

func TestServer_IssueCredentials_ASubscriberOnlyGrantCannotMintAPublisherCredential(t *testing.T) {
	// Arrange: the caller may issue subscriber credentials and nothing else
	ops := &fakeOps{}
	authz := authztest.NewAllowOnlyPermissionChecker("pubsub.credentials.issueSubscriber")
	s := pubsub.NewServer(ops, authz)

	// Act
	_, err := s.IssueCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.IssueCredentialsRequest{
		ProjectId: testProject, Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER,
		Target: &pubsubv1.IssueCredentialsRequest_TopicId{TopicId: testTopic}, UserPublicKey: testUserKey,
	})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls, "no credential may be minted without the publisher permission")
}

func TestServer_IssueCredentials_RejectsAnUnspecifiedRoleBeforeTouchingTheService(t *testing.T) {
	// Arrange
	ops := &fakeOps{}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.IssueCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.IssueCredentialsRequest{
		ProjectId: testProject, UserPublicKey: testUserKey,
	})))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"not found", pubsub.ErrNotFound, connect.CodeNotFound},
		{"invalid argument", pubsub.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"name taken", pubsub.ErrNameTaken, connect.CodeAlreadyExists},
		{"topic not active", pubsub.ErrNotActive, connect.CodeFailedPrecondition},
		{"quota exceeded", pubsub.ErrQuotaExceeded, connect.CodeResourceExhausted},
		{"immutable field", fieldmask.ErrImmutable, connect.CodeFailedPrecondition},
		{"etag mismatch", etag.ErrMismatch, connect.CodeAborted},
		{"etag missing", etag.ErrRequired, connect.CodeInvalidArgument},
		{"unexpected", errors.New("pq: connection reset"), connect.CodeInternal},
		{"NATS unreachable", fmt.Errorf("pubsub: connect to account: %w", nats.ErrNoServers), connect.CodeUnavailable},
		{"NATS connection closed", fmt.Errorf("pubsub: publish: %w", nats.ErrConnectionClosed), connect.CodeUnavailable},
		{"NATS disconnected", fmt.Errorf("pubsub: publish: %w", nats.ErrDisconnected), connect.CodeUnavailable},
		{"NATS timeout", fmt.Errorf("pubsub: publish: %w", nats.ErrTimeout), connect.CodeUnavailable},
		{"no responder", fmt.Errorf("pubsub: publish: %w", nats.ErrNoResponders), connect.CodeUnavailable},
		{"no stream responds", fmt.Errorf("pubsub: publish: %w", jetstream.ErrNoStreamResponse), connect.CodeUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			ops := &fakeOps{err: tc.err}
			s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.GetTopic(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.GetTopicRequest{ProjectId: testProject})))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
			if tc.want == connect.CodeInternal {
				require.NotContains(t, err.Error(), "connection reset")
			}
		})
	}
}

func TestServer_PublishMessage_ForwardsTheRequestAndReturnsTheSequence(t *testing.T) {
	// Arrange
	ops := &fakeOps{}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	res, err := s.PublishMessage(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.PublishMessageRequest{
		ProjectId: testProject, TopicId: testTopic, Data: []byte("hi"), Headers: map[string]string{"k": "v"},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, uint64(9), res.GetSequence())
	require.Equal(t, pubsub.PublishInput{ProjectID: testProject, TopicID: testTopic, Data: []byte("hi"), Headers: map[string]string{"k": "v"}}, ops.gotPublish)
}

func TestServer_PeekMessages_ForwardsTheSelectionAndMapsMessages(t *testing.T) {
	// Arrange
	ops := &fakeOps{}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	res, err := s.PeekMessages(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.PeekMessagesRequest{
		ProjectId: testProject, TopicId: testTopic, SubscriptionId: testSub, StartSequence: 3, Limit: 2,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, pubsub.PeekInput{ProjectID: testProject, TopicID: testTopic, SubscriptionID: testSub, StartSequence: 3, Limit: 2}, ops.gotPeek)
	require.Equal(t, uint64(4), res.GetAckFloorSequence())
	require.Len(t, res.GetMessages(), 1)
	m := res.GetMessages()[0]
	require.Equal(t, uint64(5), m.GetSequence())
	require.Equal(t, []byte("body"), m.GetData())
	require.Equal(t, map[string]string{"k": "v"}, m.GetHeaders())
	require.Equal(t, int64(9000), m.GetPublishTime().GetSeconds())
}

func TestServer_UpdateTopic_ForwardsTheResourceMaskAndReturnsTheEtag(t *testing.T) {
	// Arrange
	topic := sampleTopic()
	topic.UpdatedAt = time.Unix(7200, 5000)
	ops := &fakeOps{topic: topic}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	resource := &pubsubv1.Topic{Name: "orders", RetentionSeconds: 60, Etag: "abc"}
	mask := &fieldmaskpb.FieldMask{Paths: []string{"retention_seconds"}}

	// Act
	resp, err := s.UpdateTopic(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.UpdateTopicRequest{
		ProjectId: testProject, TopicId: testTopic, Resource: resource, UpdateMask: mask,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, ops.gotUpdateTopic.ProjectID)
	require.Equal(t, testTopic, ops.gotUpdateTopic.TopicID)
	require.Equal(t, resource, ops.gotUpdateTopic.Resource)
	require.Equal(t, mask, ops.gotUpdateTopic.UpdateMask)
	require.Equal(t, etag.FromTime(topic.UpdatedAt), resp.GetEtag())
}

func TestServer_UpdateSubscription_ForwardsTheResourceMaskAndReturnsTheEtag(t *testing.T) {
	// Arrange
	sub := sampleSub()
	sub.UpdatedAt = time.Unix(7300, 9000)
	ops := &fakeOps{sub: sub}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	resource := &pubsubv1.Subscription{MaxDeliver: 9}
	mask := &fieldmaskpb.FieldMask{Paths: []string{"max_deliver"}}

	// Act
	resp, err := s.UpdateSubscription(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.UpdateSubscriptionRequest{
		ProjectId: testProject, SubscriptionId: testSub, Resource: resource, UpdateMask: mask,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testSub, ops.gotUpdateSub.SubscriptionID)
	require.Equal(t, resource, ops.gotUpdateSub.Resource)
	require.Equal(t, mask, ops.gotUpdateSub.UpdateMask)
	require.Equal(t, etag.FromTime(sub.UpdatedAt), resp.GetEtag())
}

func TestServer_ListForwardsTheNameFilter(t *testing.T) {
	// Arrange
	ops := &fakeOps{topic: sampleTopic(), sub: sampleSub()}
	s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, topicsErr := s.ListTopics(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.ListTopicsRequest{ProjectId: testProject, Name: "orders"})))
	topicFilter := ops.gotNameFilter
	_, subsErr := s.ListSubscriptions(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.ListSubscriptionsRequest{ProjectId: testProject, TopicId: testTopic, Name: "billing"})))

	// Assert
	require.NoError(t, topicsErr)
	require.NoError(t, subsErr)
	require.Equal(t, "orders", topicFilter)
	require.Equal(t, "billing", ops.gotNameFilter)
	require.Equal(t, testTopic, ops.gotTopicFilter)
}

func TestServer_GetLimits_ReturnsTheLimitsTheServiceReports(t *testing.T) {
	// Arrange
	ops := &fakeOps{}
	srv := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := srv.GetLimits(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.GetLimitsRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetLimits(), 2)
	require.Equal(t, "topics", resp.GetLimits()[0].GetResource())
	require.Equal(t, int32(20), resp.GetLimits()[0].GetLimit())
	require.Equal(t, int32(7), resp.GetLimits()[1].GetUsed())
	require.Equal(t, testProject, ops.gotProject)
}

type openTasks struct{ err error }

func (o openTasks) CheckOpen(context.Context, string, string) error { return o.err }

func TestServer_CreateTopic_ForATask(t *testing.T) {
	cases := []struct {
		name    string
		checker taskowner.Checker
		want    connect.Code
		creates int
	}{
		{"an open task owns it", openTasks{}, 0, 1},
		{"a closed task is refused", openTasks{err: taskowner.ErrNotOpen}, connect.CodeFailedPrecondition, 0},
		{"without the check it is refused", nil, connect.CodeFailedPrecondition, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakeOps{topic: sampleTopic()}
			s := pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker(), pubsub.WithTaskChecker(tc.checker))

			_, err := s.CreateTopic(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.CreateTopicRequest{
				ProjectId: testProject, Name: "orders", TaskId: "t1",
			})))

			if tc.want == 0 {
				require.NoError(t, err)
				require.Equal(t, "t1", ops.gotCreateTopic.TaskID)
			} else {
				require.Equal(t, tc.want, connect.CodeOf(err))
			}
			require.Equal(t, tc.creates, ops.calls)
		})
	}
}
