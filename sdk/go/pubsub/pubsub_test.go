package pubsub_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/sdk/go/pubsub"
)

type mockPubSubServer struct {
	pubsubv1.UnimplementedPubSubServiceServer
	createTopic func(context.Context, *pubsubv1.CreateTopicRequest) (*pubsubv1.Topic, error)
	getTopic    func(context.Context, *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error)
	listTopics  func(context.Context, *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error)
	deleteTopic func(context.Context, *pubsubv1.DeleteTopicRequest) (*pubsubv1.Topic, error)
	updateTopic func(context.Context, *pubsubv1.UpdateTopicRequest) (*pubsubv1.Topic, error)
	updateSub   func(context.Context, *pubsubv1.UpdateSubscriptionRequest) (*pubsubv1.Subscription, error)
	createSub   func(context.Context, *pubsubv1.CreateSubscriptionRequest) (*pubsubv1.Subscription, error)
	getSub      func(context.Context, *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error)
	listSubs    func(context.Context, *pubsubv1.ListSubscriptionsRequest) (*pubsubv1.ListSubscriptionsResponse, error)
	deleteSub   func(context.Context, *pubsubv1.DeleteSubscriptionRequest) (*pubsubv1.Subscription, error)
	issueCreds  func(context.Context, *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error)
	revokeCreds func(context.Context, *pubsubv1.RevokeCredentialsRequest) (*pubsubv1.RevokeCredentialsResponse, error)
	getUsage    func(context.Context, *pubsubv1.GetUsageRequest) (*pubsubv1.GetUsageResponse, error)
	publish     func(context.Context, *pubsubv1.PublishMessageRequest) (*pubsubv1.PublishMessageResponse, error)
	peek        func(context.Context, *pubsubv1.PeekMessagesRequest) (*pubsubv1.PeekMessagesResponse, error)
}

func (m *mockPubSubServer) CreateTopic(ctx context.Context, r *pubsubv1.CreateTopicRequest) (*pubsubv1.Topic, error) {
	return m.createTopic(ctx, r)
}

func (m *mockPubSubServer) GetTopic(ctx context.Context, r *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
	return m.getTopic(ctx, r)
}

func (m *mockPubSubServer) ListTopics(ctx context.Context, r *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error) {
	return m.listTopics(ctx, r)
}

func (m *mockPubSubServer) DeleteTopic(ctx context.Context, r *pubsubv1.DeleteTopicRequest) (*pubsubv1.DeleteTopicResponse, error) {
	out, err := m.deleteTopic(ctx, r)
	if err != nil {
		return nil, err
	}
	return &pubsubv1.DeleteTopicResponse{Topic: out}, nil
}

func (m *mockPubSubServer) UpdateTopic(ctx context.Context, r *pubsubv1.UpdateTopicRequest) (*pubsubv1.Topic, error) {
	return m.updateTopic(ctx, r)
}

func (m *mockPubSubServer) UpdateSubscription(ctx context.Context, r *pubsubv1.UpdateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return m.updateSub(ctx, r)
}

func (m *mockPubSubServer) CreateSubscription(ctx context.Context, r *pubsubv1.CreateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return m.createSub(ctx, r)
}

func (m *mockPubSubServer) GetSubscription(ctx context.Context, r *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return m.getSub(ctx, r)
}

func (m *mockPubSubServer) ListSubscriptions(ctx context.Context, r *pubsubv1.ListSubscriptionsRequest) (*pubsubv1.ListSubscriptionsResponse, error) {
	return m.listSubs(ctx, r)
}

func (m *mockPubSubServer) DeleteSubscription(ctx context.Context, r *pubsubv1.DeleteSubscriptionRequest) (*pubsubv1.DeleteSubscriptionResponse, error) {
	out, err := m.deleteSub(ctx, r)
	if err != nil {
		return nil, err
	}
	return &pubsubv1.DeleteSubscriptionResponse{Subscription: out}, nil
}

func (m *mockPubSubServer) IssueCredentials(ctx context.Context, r *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error) {
	return m.issueCreds(ctx, r)
}

func (m *mockPubSubServer) RevokeCredentials(ctx context.Context, r *pubsubv1.RevokeCredentialsRequest) (*pubsubv1.RevokeCredentialsResponse, error) {
	return m.revokeCreds(ctx, r)
}

func (m *mockPubSubServer) GetUsage(ctx context.Context, r *pubsubv1.GetUsageRequest) (*pubsubv1.GetUsageResponse, error) {
	return m.getUsage(ctx, r)
}

func TestCreateTopic_SendsRequestAndReturnsTheTopic(t *testing.T) {
	// Arrange
	var got *pubsubv1.CreateTopicRequest
	client := newTestClient(t, &mockPubSubServer{
		createTopic: func(_ context.Context, r *pubsubv1.CreateTopicRequest) (*pubsubv1.Topic, error) {
			got = r
			return &pubsubv1.Topic{TopicId: "t1", Name: r.Name}, nil
		},
	})
	req := &pubsubv1.CreateTopicRequest{ProjectId: "p1", Name: "orders", RetentionSeconds: 60}

	// Act
	topic, err := client.CreateTopic(context.Background(), req)

	// Assert
	if err != nil {
		t.Fatalf("CreateTopic: %v", err)
	}
	if got.GetProjectId() != "p1" || got.GetName() != "orders" || got.GetRetentionSeconds() != 60 {
		t.Errorf("server saw %v, want the request unchanged", got)
	}
	if topic.GetTopicId() != "t1" {
		t.Errorf("topic = %v", topic)
	}
}

func TestGetAndDeleteTopicAndSubscription_AddressTheResourceByProjectAndID(t *testing.T) {
	// Arrange
	var calls []string
	record := func(op, project, id string) {
		calls = append(calls, op+":"+project+"/"+id)
	}
	client := newTestClient(t, &mockPubSubServer{
		getTopic: func(_ context.Context, r *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
			record("get-topic", r.ProjectId, r.TopicId)
			return &pubsubv1.Topic{}, nil
		},
		deleteTopic: func(_ context.Context, r *pubsubv1.DeleteTopicRequest) (*pubsubv1.Topic, error) {
			record("delete-topic", r.ProjectId, r.TopicId)
			return &pubsubv1.Topic{}, nil
		},
		getSub: func(_ context.Context, r *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
			record("get-sub", r.ProjectId, r.SubscriptionId)
			return &pubsubv1.Subscription{}, nil
		},
		deleteSub: func(_ context.Context, r *pubsubv1.DeleteSubscriptionRequest) (*pubsubv1.Subscription, error) {
			record("delete-sub", r.ProjectId, r.SubscriptionId)
			return &pubsubv1.Subscription{}, nil
		},
	})
	ctx := context.Background()

	// Act
	_, err1 := client.GetTopic(ctx, "p1", "x")
	_, err2 := client.DeleteTopic(ctx, "p1", "x")
	_, err3 := client.GetSubscription(ctx, "p1", "x")
	_, err4 := client.DeleteSubscription(ctx, "p1", "x")

	// Assert
	for _, err := range []error{err1, err2, err3, err4} {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	want := []string{"get-topic:p1/x", "delete-topic:p1/x", "get-sub:p1/x", "delete-sub:p1/x"}
	if len(calls) != len(want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Errorf("calls[%d] = %q, want %q", i, calls[i], want[i])
		}
	}
}

func TestCreateSubscription_SendsRequestAndReturnsTheSubscription(t *testing.T) {
	// Arrange
	var got *pubsubv1.CreateSubscriptionRequest
	client := newTestClient(t, &mockPubSubServer{
		createSub: func(_ context.Context, r *pubsubv1.CreateSubscriptionRequest) (*pubsubv1.Subscription, error) {
			got = r
			return &pubsubv1.Subscription{SubscriptionId: "s1", TopicId: r.TopicId}, nil
		},
	})
	req := &pubsubv1.CreateSubscriptionRequest{ProjectId: "p1", TopicId: "t1", Name: "worker", StartFrom: pubsubv1.StartFrom_START_FROM_NEW}

	// Act
	sub, err := client.CreateSubscription(context.Background(), req)

	// Assert
	if err != nil {
		t.Fatalf("CreateSubscription: %v", err)
	}
	if got.GetTopicId() != "t1" || got.GetStartFrom() != pubsubv1.StartFrom_START_FROM_NEW {
		t.Errorf("server saw %v, want the request unchanged", got)
	}
	if sub.GetSubscriptionId() != "s1" {
		t.Errorf("subscription = %v", sub)
	}
}

func TestListTopics_FollowsPageTokens(t *testing.T) {
	// Arrange
	var tokens []string
	client := newTestClient(t, &mockPubSubServer{
		listTopics: func(_ context.Context, r *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error) {
			tokens = append(tokens, r.PageToken)
			if r.PageToken == "" {
				return &pubsubv1.ListTopicsResponse{Topics: []*pubsubv1.Topic{{TopicId: "t1"}}, NextPageToken: "n2"}, nil
			}
			return &pubsubv1.ListTopicsResponse{Topics: []*pubsubv1.Topic{{TopicId: "t2"}}}, nil
		},
	})

	// Act
	var ids []string
	for tp, err := range client.ListTopics(context.Background(), "p1") {
		if err != nil {
			t.Fatalf("ListTopics: %v", err)
		}
		ids = append(ids, tp.GetTopicId())
	}

	// Assert
	if len(ids) != 2 || ids[0] != "t1" || ids[1] != "t2" {
		t.Errorf("ids = %v, want [t1 t2]", ids)
	}
	if len(tokens) != 2 || tokens[1] != "n2" {
		t.Errorf("page tokens = %v, want [\"\" n2]", tokens)
	}
}

func TestListSubscriptions_PassesTheTopicFilterOnEveryPage(t *testing.T) {
	// Arrange
	var seen []*pubsubv1.ListSubscriptionsRequest
	client := newTestClient(t, &mockPubSubServer{
		listSubs: func(_ context.Context, r *pubsubv1.ListSubscriptionsRequest) (*pubsubv1.ListSubscriptionsResponse, error) {
			seen = append(seen, r)
			if r.PageToken == "" {
				return &pubsubv1.ListSubscriptionsResponse{Subscriptions: []*pubsubv1.Subscription{{SubscriptionId: "s1"}}, NextPageToken: "n2"}, nil
			}
			return &pubsubv1.ListSubscriptionsResponse{Subscriptions: []*pubsubv1.Subscription{{SubscriptionId: "s2"}}}, nil
		},
	})

	// Act
	var ids []string
	for s, err := range client.ListSubscriptions(context.Background(), "p1", "t1") {
		if err != nil {
			t.Fatalf("ListSubscriptions: %v", err)
		}
		ids = append(ids, s.GetSubscriptionId())
	}

	// Assert
	if len(ids) != 2 {
		t.Errorf("ids = %v, want 2", ids)
	}
	for _, r := range seen {
		if r.ProjectId != "p1" || r.TopicId != "t1" {
			t.Errorf("request %v lost a filter", r)
		}
	}
}

func TestListTopics_YieldsTheServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockPubSubServer{
		listTopics: func(context.Context, *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "no")
		},
	})

	// Act
	var gotErr error
	for _, err := range client.ListTopics(context.Background(), "p1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.PermissionDenied {
		t.Errorf("error = %v, want PermissionDenied", gotErr)
	}
}

func TestIssueCredentials_SendsRequestAndReturnsTheJWTAndServerURL(t *testing.T) {
	// Arrange
	var got *pubsubv1.IssueCredentialsRequest
	client := newTestClient(t, &mockPubSubServer{
		issueCreds: func(_ context.Context, r *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error) {
			got = r
			return &pubsubv1.IssueCredentialsResponse{UserJwt: "jwt", ServerUrl: "tls://nats.example.com:4222"}, nil
		},
	})
	req := &pubsubv1.IssueCredentialsRequest{
		ProjectId: "p1", Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER,
		Target: &pubsubv1.IssueCredentialsRequest_TopicId{TopicId: "t1"}, UserPublicKey: "UABC",
	}

	// Act
	resp, err := client.IssueCredentials(context.Background(), req)

	// Assert
	if err != nil {
		t.Fatalf("IssueCredentials: %v", err)
	}
	if got.GetTopicId() != "t1" || got.GetUserPublicKey() != "UABC" {
		t.Errorf("server saw %v, want the request unchanged", got)
	}
	if resp.GetUserJwt() != "jwt" || resp.GetServerUrl() == "" {
		t.Errorf("resp = %v", resp)
	}
}

func TestRevokeCredentialsAndGetUsage_AddressTheProject(t *testing.T) {
	// Arrange
	var revoked *pubsubv1.RevokeCredentialsRequest
	var usageProject string
	client := newTestClient(t, &mockPubSubServer{
		revokeCreds: func(_ context.Context, r *pubsubv1.RevokeCredentialsRequest) (*pubsubv1.RevokeCredentialsResponse, error) {
			revoked = r
			return &pubsubv1.RevokeCredentialsResponse{}, nil
		},
		getUsage: func(_ context.Context, r *pubsubv1.GetUsageRequest) (*pubsubv1.GetUsageResponse, error) {
			usageProject = r.ProjectId
			return &pubsubv1.GetUsageResponse{RetainedMessages: 7}, nil
		},
	})
	ctx := context.Background()

	// Act
	errRevoke := client.RevokeCredentials(ctx, "p1", "UABC")
	usage, errUsage := client.GetUsage(ctx, "p1")

	// Assert
	if errRevoke != nil || errUsage != nil {
		t.Fatalf("errors: %v, %v", errRevoke, errUsage)
	}
	if revoked.GetProjectId() != "p1" || revoked.GetUserPublicKey() != "UABC" {
		t.Errorf("revoke saw %v", revoked)
	}
	if usageProject != "p1" || usage.GetRetainedMessages() != 7 {
		t.Errorf("usage project=%q usage=%v", usageProject, usage)
	}
}

func (m *mockPubSubServer) PublishMessage(ctx context.Context, r *pubsubv1.PublishMessageRequest) (*pubsubv1.PublishMessageResponse, error) {
	return m.publish(ctx, r)
}

func (m *mockPubSubServer) PeekMessages(ctx context.Context, r *pubsubv1.PeekMessagesRequest) (*pubsubv1.PeekMessagesResponse, error) {
	return m.peek(ctx, r)
}

func TestPublishMessage_SendsPayloadAndHeadersAndReturnsTheSequence(t *testing.T) {
	// Arrange
	var got *pubsubv1.PublishMessageRequest
	client := newTestClient(t, &mockPubSubServer{
		publish: func(_ context.Context, r *pubsubv1.PublishMessageRequest) (*pubsubv1.PublishMessageResponse, error) {
			got = r
			return &pubsubv1.PublishMessageResponse{Sequence: 42}, nil
		},
	})

	// Act
	seq, err := client.PublishMessage(context.Background(), "p1", "t1", []byte("hi"), map[string]string{"k": "v"})

	// Assert
	if err != nil {
		t.Fatalf("PublishMessage: %v", err)
	}
	if seq != 42 {
		t.Errorf("sequence = %d, want 42", seq)
	}
	if got.GetProjectId() != "p1" || got.GetTopicId() != "t1" || string(got.GetData()) != "hi" || got.GetHeaders()["k"] != "v" {
		t.Errorf("server saw %v", got)
	}
}

func TestPublishMessage_SurfacesServerErrors(t *testing.T) {
	client := newTestClient(t, &mockPubSubServer{
		publish: func(context.Context, *pubsubv1.PublishMessageRequest) (*pubsubv1.PublishMessageResponse, error) {
			return nil, status.Error(codes.FailedPrecondition, "topic is PENDING")
		},
	})

	_, err := client.PublishMessage(context.Background(), "p1", "t1", []byte("hi"), nil)

	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("err = %v, want FailedPrecondition", err)
	}
}

func TestPeekMessages_SendsTheSelectionAndReturnsTheMessages(t *testing.T) {
	// Arrange
	var got *pubsubv1.PeekMessagesRequest
	client := newTestClient(t, &mockPubSubServer{
		peek: func(_ context.Context, r *pubsubv1.PeekMessagesRequest) (*pubsubv1.PeekMessagesResponse, error) {
			got = r
			return &pubsubv1.PeekMessagesResponse{
				AckFloorSequence: 4,
				Messages:         []*pubsubv1.TopicMessage{{Sequence: 5, Data: []byte("body")}},
			}, nil
		},
	})
	req := &pubsubv1.PeekMessagesRequest{ProjectId: "p1", TopicId: "t1", SubscriptionId: "s1", StartSequence: 3, Limit: 2}

	// Act
	res, err := client.PeekMessages(context.Background(), req)

	// Assert
	if err != nil {
		t.Fatalf("PeekMessages: %v", err)
	}
	if got.GetSubscriptionId() != "s1" || got.GetStartSequence() != 3 || got.GetLimit() != 2 {
		t.Errorf("server saw %v", got)
	}
	if res.GetAckFloorSequence() != 4 || len(res.GetMessages()) != 1 || string(res.GetMessages()[0].GetData()) != "body" {
		t.Errorf("response = %v", res)
	}
}

func TestUpdateTopicAndSubscription_PassTheRequestThrough(t *testing.T) {
	// Arrange
	var gotTopic *pubsubv1.UpdateTopicRequest
	var gotSub *pubsubv1.UpdateSubscriptionRequest
	client := newTestClient(t, &mockPubSubServer{
		updateTopic: func(_ context.Context, r *pubsubv1.UpdateTopicRequest) (*pubsubv1.Topic, error) {
			gotTopic = r
			return &pubsubv1.Topic{TopicId: r.TopicId, Etag: "e2"}, nil
		},
		updateSub: func(_ context.Context, r *pubsubv1.UpdateSubscriptionRequest) (*pubsubv1.Subscription, error) {
			gotSub = r
			return &pubsubv1.Subscription{SubscriptionId: r.SubscriptionId, Etag: "e3"}, nil
		},
	})
	ctx := context.Background()
	topicReq := &pubsubv1.UpdateTopicRequest{
		ProjectId: "p1", TopicId: "t1",
		Resource:   &pubsubv1.Topic{MaxBytes: 5, Etag: "e1"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_bytes"}},
	}
	subReq := &pubsubv1.UpdateSubscriptionRequest{
		ProjectId: "p1", SubscriptionId: "s1",
		Resource:   &pubsubv1.Subscription{MaxDeliver: 4},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_deliver"}},
	}

	// Act
	topic, err1 := client.UpdateTopic(ctx, topicReq)
	sub, err2 := client.UpdateSubscription(ctx, subReq)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err1, err2)
	}
	if gotTopic.GetResource().GetMaxBytes() != 5 || gotTopic.GetResource().GetEtag() != "e1" || gotTopic.GetUpdateMask().GetPaths()[0] != "max_bytes" {
		t.Errorf("UpdateTopic request = %+v", gotTopic)
	}
	if gotSub.GetResource().GetMaxDeliver() != 4 || gotSub.GetUpdateMask().GetPaths()[0] != "max_deliver" {
		t.Errorf("UpdateSubscription request = %+v", gotSub)
	}
	if topic.Etag != "e2" || sub.Etag != "e3" {
		t.Errorf("etags = %q, %q", topic.Etag, sub.Etag)
	}
}

func TestPublishMessage_SendsTheRequestIDWhenGiven(t *testing.T) {
	// Arrange
	var got string
	client := newTestClient(t, &mockPubSubServer{
		publish: func(_ context.Context, r *pubsubv1.PublishMessageRequest) (*pubsubv1.PublishMessageResponse, error) {
			got = r.GetRequestId()
			return &pubsubv1.PublishMessageResponse{Sequence: 1}, nil
		},
	})

	// Act
	_, err := client.PublishMessage(context.Background(), "p1", "t1", []byte("hi"), nil, pubsub.WithPublishRequestID("req-1"))

	// Assert
	if err != nil || got != "req-1" {
		t.Errorf("request_id = %q, error %v", got, err)
	}
}
