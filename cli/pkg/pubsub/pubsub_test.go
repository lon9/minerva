package pubsub_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nkeys"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type fakePubSubServer struct {
	pubsubv1.UnimplementedPubSubServiceServer

	createdTopic *pubsubv1.CreateTopicRequest
	deletedTopic *pubsubv1.DeleteTopicRequest
	updatedTopic *pubsubv1.UpdateTopicRequest
	updatedSub   *pubsubv1.UpdateSubscriptionRequest
	listedTopics *pubsubv1.ListTopicsRequest
	createdSub   *pubsubv1.CreateSubscriptionRequest
	listedSubs   *pubsubv1.ListSubscriptionsRequest
	deletedSub   *pubsubv1.DeleteSubscriptionRequest
	issued       *pubsubv1.IssueCredentialsRequest
	revoked      *pubsubv1.RevokeCredentialsRequest
	usageProject string
	published    *pubsubv1.PublishMessageRequest
	peeked       *pubsubv1.PeekMessagesRequest
	issueErr     error
}

func (f *fakePubSubServer) CreateTopic(_ context.Context, r *pubsubv1.CreateTopicRequest) (*pubsubv1.Topic, error) {
	f.createdTopic = r
	return &pubsubv1.Topic{TopicId: "t-1", Name: r.Name, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Pending"}}, nil
}

func (f *fakePubSubServer) GetTopic(_ context.Context, r *pubsubv1.GetTopicRequest) (*pubsubv1.Topic, error) {
	return &pubsubv1.Topic{TopicId: r.TopicId, Etag: "e1", Name: "orders", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}}, nil
}

func (f *fakePubSubServer) ListTopics(_ context.Context, r *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error) {
	f.listedTopics = r
	return &pubsubv1.ListTopicsResponse{Topics: []*pubsubv1.Topic{
		{TopicId: "t-1", Name: "orders", RetentionSeconds: 3600, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}},
	}}, nil
}

func (f *fakePubSubServer) DeleteTopic(_ context.Context, r *pubsubv1.DeleteTopicRequest) (*pubsubv1.DeleteTopicResponse, error) {
	f.deletedTopic = r
	return &pubsubv1.DeleteTopicResponse{Topic: &pubsubv1.Topic{TopicId: r.TopicId}}, nil
}

func (f *fakePubSubServer) GetSubscription(_ context.Context, r *pubsubv1.GetSubscriptionRequest) (*pubsubv1.Subscription, error) {
	return &pubsubv1.Subscription{SubscriptionId: r.SubscriptionId, Etag: "e1"}, nil
}

func (f *fakePubSubServer) UpdateTopic(_ context.Context, r *pubsubv1.UpdateTopicRequest) (*pubsubv1.Topic, error) {
	f.updatedTopic = r
	return &pubsubv1.Topic{TopicId: r.TopicId, Name: "orders", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}}, nil
}

func (f *fakePubSubServer) UpdateSubscription(_ context.Context, r *pubsubv1.UpdateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	f.updatedSub = r
	return &pubsubv1.Subscription{SubscriptionId: r.SubscriptionId, Name: "worker", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}}, nil
}

func (f *fakePubSubServer) CreateSubscription(_ context.Context, r *pubsubv1.CreateSubscriptionRequest) (*pubsubv1.Subscription, error) {
	f.createdSub = r
	return &pubsubv1.Subscription{SubscriptionId: "s-1", TopicId: r.TopicId, Name: r.Name, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Pending"}}, nil
}

func (f *fakePubSubServer) ListSubscriptions(_ context.Context, r *pubsubv1.ListSubscriptionsRequest) (*pubsubv1.ListSubscriptionsResponse, error) {
	f.listedSubs = r
	return &pubsubv1.ListSubscriptionsResponse{Subscriptions: []*pubsubv1.Subscription{
		{SubscriptionId: "s-1", TopicId: "t-1", Name: "worker", StartFrom: pubsubv1.StartFrom_START_FROM_NEW, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}},
	}}, nil
}

func (f *fakePubSubServer) DeleteSubscription(_ context.Context, r *pubsubv1.DeleteSubscriptionRequest) (*pubsubv1.DeleteSubscriptionResponse, error) {
	f.deletedSub = r
	return &pubsubv1.DeleteSubscriptionResponse{Subscription: &pubsubv1.Subscription{SubscriptionId: r.SubscriptionId}}, nil
}

func (f *fakePubSubServer) IssueCredentials(_ context.Context, r *pubsubv1.IssueCredentialsRequest) (*pubsubv1.IssueCredentialsResponse, error) {
	f.issued = r
	if f.issueErr != nil {
		return nil, f.issueErr
	}
	return &pubsubv1.IssueCredentialsResponse{UserJwt: signUserJWT(r.UserPublicKey), ServerUrl: "tls://nats.example.com:4222"}, nil
}

func (f *fakePubSubServer) RevokeCredentials(_ context.Context, r *pubsubv1.RevokeCredentialsRequest) (*pubsubv1.RevokeCredentialsResponse, error) {
	f.revoked = r
	return &pubsubv1.RevokeCredentialsResponse{}, nil
}

func (f *fakePubSubServer) GetUsage(_ context.Context, r *pubsubv1.GetUsageRequest) (*pubsubv1.GetUsageResponse, error) {
	f.usageProject = r.ProjectId
	return &pubsubv1.GetUsageResponse{RetainedBytes: 2048, RetainedMessages: 12, Connections: 3}, nil
}

// signUserJWT signs a real (throwaway-account) user JWT so the CLI's .creds
// formatting, which decodes the claims, has something valid to work on.
func signUserJWT(userPublicKey string) string {
	account, _ := nkeys.CreateAccount()
	claims := jwt.NewUserClaims(userPublicKey)
	token, err := claims.Encode(account)
	if err != nil {
		panic(err)
	}
	return token
}

func TestTopicsCreate_SendsTheFlagsAndShowsTheTopic(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "topics", "create", "orders",
		"--project", "p-1", "--retention", "2h", "--max-bytes", "1048576", "--max-msg-bytes", "4096")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.createdTopic
	if got == nil || got.ProjectId != "p-1" || got.Name != "orders" || got.RetentionSeconds != 7200 || got.MaxBytes != 1048576 || got.MaxMsgBytes != 4096 {
		t.Fatalf("CreateTopic got %+v", got)
	}
	if out := stdout.String(); !strings.Contains(out, "t-1") || !strings.Contains(out, "In progress") {
		t.Errorf("output lacks the topic id and state:\n%s", out)
	}
}

func TestTopicsList_ShowsActiveTopics(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "topics", "list", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.listedTopics.GetProjectId() != "p-1" {
		t.Errorf("ListTopics got %+v", fake.listedTopics)
	}
	for _, want := range []string{"orders", "Available", "1h0m0s"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestTopicsDelete_WithYesDeletesWithoutPrompting(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "topics", "delete", topicID, "--project", "p-1", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.deletedTopic.GetProjectId() != "p-1" || fake.deletedTopic.GetTopicId() != topicID {
		t.Errorf("DeleteTopic got %+v", fake.deletedTopic)
	}
}

func TestTopicsDelete_WithoutYesOnANonTerminalRefusesToDelete(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "topics", "delete", topicID, "--project", "p-1")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v, want a refusal naming --yes", err)
	}
	if fake.deletedTopic != nil {
		t.Errorf("DeleteTopic was called: %+v", fake.deletedTopic)
	}
}

func TestSubscriptionsCreate_MapsFlagsToTheRequest(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "create", "worker",
		"--project", "p-1", "--topic", "t-1", "--ack-wait", "45s", "--max-deliver", "3", "--start-from", "new")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.createdSub
	if got == nil || got.ProjectId != "p-1" || got.TopicId != "t-1" || got.Name != "worker" ||
		got.AckWaitSeconds != 45 || got.MaxDeliver != 3 || got.StartFrom != pubsubv1.StartFrom_START_FROM_NEW {
		t.Fatalf("CreateSubscription got %+v", got)
	}
}

func TestSubscriptionsCreate_RejectsAnUnknownStartFrom(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "create", "worker",
		"--project", "p-1", "--topic", "t-1", "--start-from", "yesterday")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "start-from") {
		t.Fatalf("err = %v, want a --start-from error", err)
	}
	if fake.createdSub != nil {
		t.Errorf("CreateSubscription was called: %+v", fake.createdSub)
	}
}

func TestSubscriptionsListAndDelete_UseTheTopicFilterAndID(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	errList := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "list", "--project", "p-1", "--topic", "t-1")
	errDelete := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "delete", subID, "--project", "p-1", "--yes")

	// Assert
	if errList != nil || errDelete != nil {
		t.Fatalf("errors: %v, %v", errList, errDelete)
	}
	if fake.listedSubs.GetTopicId() != "t-1" {
		t.Errorf("ListSubscriptions got %+v", fake.listedSubs)
	}
	if fake.deletedSub.GetSubscriptionId() != subID {
		t.Errorf("DeleteSubscription got %+v", fake.deletedSub)
	}
	for _, want := range []string{"worker", "NEW"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestCredentialsIssue_ForATopicWithAGivenPublicKeyPrintsOnlyTheJWT(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)
	kp, _ := nkeys.CreateUser()
	pub, _ := kp.PublicKey()

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "credentials", "issue",
		"--project", "p-1", "--topic", topicID, "--public-key", pub, "--ttl", "30m")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	got := fake.issued
	if got.GetRole() != pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER || got.GetTopicId() != topicID ||
		got.GetUserPublicKey() != pub || got.GetTtlSeconds() != 1800 {
		t.Fatalf("IssueCredentials got %+v", got)
	}
	if out := stdout.String(); !strings.HasPrefix(out, "eyJ") || strings.Contains(out, "SEED") {
		t.Errorf("want the JWT and no seed:\n%s", out)
	}
}

func TestCredentialsIssue_ForASubscriptionWithoutAPublicKeyGeneratesAKeyPairAndWritesACredsFile(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)
	outPath := filepath.Join(t.TempDir(), "worker.creds")

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "credentials", "issue",
		"--project", "p-1", "--subscription", subID, "--out", outPath)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	got := fake.issued
	if got.GetRole() != pubsubv1.CredentialRole_CREDENTIAL_ROLE_SUBSCRIBER || got.GetSubscriptionId() != subID {
		t.Fatalf("IssueCredentials got %+v", got)
	}
	if !nkeys.IsValidPublicUserKey(got.GetUserPublicKey()) {
		t.Errorf("generated public key %q is not a valid NKey user key", got.GetUserPublicKey())
	}
	body, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read creds: %v", err)
	}
	for _, want := range []string{"eyJ", "-----BEGIN USER NKEY SEED-----"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("creds file lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(stdout.String(), "SEED") {
		t.Errorf("the seed leaked to stdout:\n%s", stdout.String())
	}
	if info, _ := os.Stat(outPath); info.Mode().Perm() != 0o600 {
		t.Errorf("creds file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestCredentialsIssue_RequiresExactlyOneOfTopicAndSubscription(t *testing.T) {
	for name, args := range map[string][]string{
		"neither": {"--project", "p-1"},
		"both":    {"--project", "p-1", "--topic", "t-1", "--subscription", "s-1"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakePubSubServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execPubSubCommand(t, f, stdout, append([]string{"pubsub", "credentials", "issue"}, args...)...)

			// Assert
			if err == nil {
				t.Fatalf("want an error, got output:\n%s", stdout.String())
			}
			if fake.issued != nil {
				t.Errorf("IssueCredentials was called: %+v", fake.issued)
			}
		})
	}
}

func TestCredentialsIssue_SurfacesTheServerError(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{issueErr: status.Error(codes.PermissionDenied, "suspended")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "credentials", "issue",
		"--project", "p-1", "--topic", topicID, "--public-key", "UABC")

	// Assert
	if err == nil {
		t.Fatalf("want an error, got output:\n%s", stdout.String())
	}
}

func TestCredentialsRevoke_SendsTheProjectAndPublicKey(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "credentials", "revoke", "UABC", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.revoked.GetProjectId() != "p-1" || fake.revoked.GetUserPublicKey() != "UABC" {
		t.Errorf("RevokeCredentials got %+v", fake.revoked)
	}
}

func TestUsage_ShowsRetainedDataAndConnections(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "usage", "--project", "p-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.usageProject != "p-1" {
		t.Errorf("GetUsage project = %q", fake.usageProject)
	}
	for _, want := range []string{"2048", "12", "3"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func (f *fakePubSubServer) PublishMessage(_ context.Context, r *pubsubv1.PublishMessageRequest) (*pubsubv1.PublishMessageResponse, error) {
	f.published = r
	return &pubsubv1.PublishMessageResponse{Sequence: 77}, nil
}

func (f *fakePubSubServer) PeekMessages(_ context.Context, r *pubsubv1.PeekMessagesRequest) (*pubsubv1.PeekMessagesResponse, error) {
	f.peeked = r
	return &pubsubv1.PeekMessagesResponse{
		AckFloorSequence: 4,
		Messages: []*pubsubv1.TopicMessage{
			{Sequence: 5, Data: []byte("first body"), Headers: map[string]string{"trace-id": "abc"}},
		},
	}, nil
}

func TestMessagesPublish_SendsTheDataFlagAndHeadersAndPrintsTheSequence(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "messages", "publish", topicID, "--project", "p-1",
		"--data", "hello", "--header", "trace-id=abc", "--header", "kind: order")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.published.GetProjectId() != "p-1" || fake.published.GetTopicId() != topicID || string(fake.published.GetData()) != "hello" {
		t.Errorf("server saw %v", fake.published)
	}
	if h := fake.published.GetHeaders(); h["trace-id"] != "abc" || h["kind"] != "order" {
		t.Errorf("headers = %v", h)
	}
	if !strings.Contains(stdout.String(), "77") {
		t.Errorf("output lacks the sequence:\n%s", stdout.String())
	}
}

func TestMessagesPublish_ReadsTheDataFromAFile(t *testing.T) {
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)
	path := filepath.Join(t.TempDir(), "payload.json")
	if err := os.WriteFile(path, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	err := execPubSubCommand(t, f, stdout, "pubsub", "messages", "publish", topicID, "--project", "p-1", "--file", path)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if string(fake.published.GetData()) != `{"a":1}` {
		t.Errorf("data = %q", fake.published.GetData())
	}
}

func TestMessagesPublish_RejectsBadInputBeforeCallingTheServer(t *testing.T) {
	cases := map[string][]string{
		"no data":         {"pubsub", "messages", "publish", topicID, "--project", "p-1"},
		"data and file":   {"pubsub", "messages", "publish", topicID, "--project", "p-1", "--data", "x", "--file", "y"},
		"header w/o name": {"pubsub", "messages", "publish", topicID, "--project", "p-1", "--data", "x", "--header", "nonsense"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakePubSubServer{}
			f, stdout := newTestFactory(t, fake)

			err := execPubSubCommand(t, f, stdout, args...)

			if err == nil {
				t.Fatal("want an error")
			}
			if fake.published != nil {
				t.Errorf("server was called: %v", fake.published)
			}
		})
	}
}

func TestMessagesPeek_SendsTheSelectionAndPrintsMessages(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "messages", "peek", topicID, "--project", "p-1",
		"--subscription", subID, "--from-sequence", "3", "--limit", "10")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	p := fake.peeked
	if p.GetProjectId() != "p-1" || p.GetTopicId() != topicID || p.GetSubscriptionId() != subID || p.GetStartSequence() != 3 || p.GetLimit() != 10 {
		t.Errorf("server saw %v", p)
	}
	for _, want := range []string{"first body", "trace-id=abc", "5"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestTopicsUpdate_BuildsTheMaskFromTheGivenFlagsOnly(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "topics", "update", topicID,
		"--project", "p-1", "--retention", "2h", "--max-msg-bytes", "4096")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.updatedTopic
	if got.GetResource().GetEtag() != "e1" {
		t.Errorf("etag = %q, want the one read", got.GetResource().GetEtag())
	}
	if got.GetProjectId() != "p-1" || got.GetTopicId() != topicID {
		t.Fatalf("UpdateTopic got %+v", got)
	}
	if got.GetResource().GetRetentionSeconds() != 7200 || got.GetResource().GetMaxMsgBytes() != 4096 {
		t.Errorf("resource = %+v", got.GetResource())
	}
	if paths := strings.Join(got.GetUpdateMask().GetPaths(), ","); paths != "retention_seconds,max_msg_bytes" {
		t.Errorf("update_mask = %q, want only the flags given", paths)
	}
}

func TestTopicsUpdate_WithoutFlagsIsRefusedBeforeCallingTheServer(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "topics", "update", topicID, "--project", "p-1")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "nothing to update") {
		t.Fatalf("err = %v, want nothing to update", err)
	}
	if fake.updatedTopic != nil {
		t.Errorf("the server was called: %+v", fake.updatedTopic)
	}
}

func TestSubscriptionsUpdate_BuildsTheMaskFromTheGivenFlagsOnly(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "update", subID,
		"--project", "p-1", "--ack-wait", "90s")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.updatedSub
	if got.GetProjectId() != "p-1" || got.GetSubscriptionId() != subID || got.GetResource().GetAckWaitSeconds() != 90 {
		t.Fatalf("UpdateSubscription got %+v", got)
	}
	if paths := strings.Join(got.GetUpdateMask().GetPaths(), ","); paths != "ack_wait_seconds" {
		t.Errorf("update_mask = %q, want ack_wait_seconds only", paths)
	}
}

func TestSubscriptionsListAndCreate_ResolveATopicNameToItsID(t *testing.T) {
	// Arrange (the fake lists Topic "orders" as t-1)
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	listErr := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "list", "--project", "p-1", "--topic", "orders")
	listedWith := fake.listedSubs.GetTopicId()
	createErr := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "create", "worker", "--project", "p-1", "--topic", "orders")

	// Assert
	if listErr != nil || listedWith != "t-1" {
		t.Errorf("list: err=%v, topic_id sent = %q, want t-1", listErr, listedWith)
	}
	if createErr != nil || fake.createdSub.GetTopicId() != "t-1" {
		t.Errorf("create: err=%v, topic_id sent = %q, want t-1", createErr, fake.createdSub.GetTopicId())
	}
}

func TestSubscriptionsUpdate_WithoutFlagsIsRefusedBeforeCallingTheServer(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "update", subID, "--project", "p-1")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "nothing to update") {
		t.Fatalf("err = %v, want nothing to update", err)
	}
}

func TestTopicsAndSubscriptionsByName_ResolveTheNameToTheID(t *testing.T) {
	// Arrange (the fake lists Topic "orders" as t-1 and Subscription "worker" as s-1)
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	topicErr := execPubSubCommand(t, f, stdout, "pubsub", "topics", "delete", "orders", "--project", "p-1", "--yes")
	subErr := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "update", "worker", "--project", "p-1", "--topic", "orders", "--max-deliver", "3")
	listedWith := fake.listedSubs.GetTopicId()
	unknownErr := execPubSubCommand(t, f, stdout, "pubsub", "subscriptions", "get", "nope", "--project", "p-1")

	// Assert
	if topicErr != nil || fake.deletedTopic.GetTopicId() != "t-1" {
		t.Errorf("topic delete: err=%v got %+v", topicErr, fake.deletedTopic)
	}
	if fake.updatedSub.GetResource().GetEtag() != "e1" {
		t.Errorf("subscription etag = %q, want the one read", fake.updatedSub.GetResource().GetEtag())
	}
	if subErr != nil || fake.updatedSub.GetSubscriptionId() != "s-1" {
		t.Errorf("subscription update: err=%v got %+v", subErr, fake.updatedSub)
	}
	if listedWith != "t-1" {
		t.Errorf("the --topic name was not resolved before listing: got topic %q", listedWith)
	}
	if unknownErr == nil {
		t.Error("get of an unknown name: expected an error")
	}
}

func TestMessagesAndCredentialsByName_ResolveTheNames(t *testing.T) {
	// Arrange (the fake lists Topic "orders" as t-1 and Subscription "worker" as s-1)
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)
	kp, _ := nkeys.CreateUser()
	pub, _ := kp.PublicKey()

	// Act
	publishErr := execPubSubCommand(t, f, stdout, "pubsub", "messages", "publish", "orders", "--project", "p-1", "--data", "hello")
	peekErr := execPubSubCommand(t, f, stdout, "pubsub", "messages", "peek", "orders", "--project", "p-1", "--subscription", "worker")
	issueErr := execPubSubCommand(t, f, stdout, "pubsub", "credentials", "issue", "--project", "p-1", "--topic", "orders", "--public-key", pub)

	// Assert
	if publishErr != nil || fake.published.GetTopicId() != "t-1" {
		t.Errorf("publish: err=%v got %+v", publishErr, fake.published)
	}
	if peekErr != nil || fake.peeked.GetTopicId() != "t-1" || fake.peeked.GetSubscriptionId() != "s-1" {
		t.Errorf("peek: err=%v got %+v", peekErr, fake.peeked)
	}
	if issueErr != nil || fake.issued.GetTopicId() != "t-1" {
		t.Errorf("credentials issue: err=%v got %+v", issueErr, fake.issued)
	}
}

func TestCredentialsIssue_SubscriptionTopicNarrowsASubscriptionNameToOneTopic(t *testing.T) {
	// Arrange (the fake lists Subscription "worker" as s-1 under Topic "orders" as t-1)
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)
	kp, _ := nkeys.CreateUser()
	pub, _ := kp.PublicKey()

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "credentials", "issue", "--project", "p-1",
		"--subscription", "worker", "--subscription-topic", "orders", "--public-key", pub)

	// Assert
	if err != nil || fake.issued.GetSubscriptionId() != "s-1" {
		t.Errorf("err=%v issued=%+v", err, fake.issued)
	}
	if fake.listedSubs.GetTopicId() != "t-1" {
		t.Errorf("subscriptions were listed for topic %q, want t-1", fake.listedSubs.GetTopicId())
	}
}

func TestCredentialsIssue_SubscriptionTopicWithoutASubscriptionFailsBeforeTheCall(t *testing.T) {
	// Arrange
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execPubSubCommand(t, f, stdout, "pubsub", "credentials", "issue", "--project", "p-1",
		"--topic", "orders", "--subscription-topic", "orders")

	// Assert
	if err == nil || fake.issued != nil {
		t.Errorf("err=%v issued=%+v, want an error and no issue", err, fake.issued)
	}
}

func TestMessagesPublish_SendsTheRequestID(t *testing.T) {
	fake := &fakePubSubServer{}
	f, stdout := newTestFactory(t, fake)

	err := execPubSubCommand(t, f, stdout, "pubsub", "messages", "publish", topicID, "--project", "p-1", "--data", "x", "--request-id", "req-7")

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.published.GetRequestId() != "req-7" {
		t.Errorf("request_id = %q, want req-7", fake.published.GetRequestId())
	}
}
