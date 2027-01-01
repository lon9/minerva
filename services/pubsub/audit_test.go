package pubsub_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/authztest"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/pubsub"
)

type fakeAuditRecorder = auditlogtest.Recorder

func newAuditedServer(ops *fakeOps, rec auditlog.Recorder) *pubsub.Server {
	return pubsub.NewServer(ops, authztest.NewAllowAllPermissionChecker(), pubsub.WithAuditRecorder(rec))
}

func TestServer_WriteRPCs_RecordASuccessEventScopedToTheProject(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		call     func(*pubsub.Server) error
		action   string
		resource string
		id       string
		metadata string
	}{
		{"CreateTopic", func(s *pubsub.Server) error {
			_, err := s.CreateTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.CreateTopicRequest{ProjectId: testProject, Name: "orders"})))
			return err
		}, "pubsub.topics.create", "topic", testTopic, `{"name":"orders"}`},
		{"UpdateTopic", func(s *pubsub.Server) error {
			_, err := s.UpdateTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.UpdateTopicRequest{
				ProjectId: testProject, TopicId: testTopic, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_bytes", "retention_seconds"}},
			})))
			return err
		}, "pubsub.topics.update", "topic", testTopic, `{"name":"orders","changed_fields":"max_bytes,retention_seconds"}`},
		{"UpdateSubscription", func(s *pubsub.Server) error {
			_, err := s.UpdateSubscription(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.UpdateSubscriptionRequest{
				ProjectId: testProject, SubscriptionId: testSub, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"max_deliver"}},
			})))
			return err
		}, "pubsub.subscriptions.update", "subscription", testSub, `{"name":"billing","topic_id":"` + testTopic + `","changed_fields":"max_deliver"}`},
		{"DeleteTopic", func(s *pubsub.Server) error {
			_, err := s.DeleteTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.DeleteTopicRequest{ProjectId: testProject, TopicId: testTopic})))
			return err
		}, "pubsub.topics.delete", "topic", testTopic, `{"name":"orders"}`},
		{"CreateSubscription", func(s *pubsub.Server) error {
			_, err := s.CreateSubscription(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.CreateSubscriptionRequest{ProjectId: testProject, TopicId: testTopic, Name: "billing"})))
			return err
		}, "pubsub.subscriptions.create", "subscription", testSub, `{"name":"billing","topic_id":"` + testTopic + `"}`},
		{"DeleteSubscription", func(s *pubsub.Server) error {
			_, err := s.DeleteSubscription(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.DeleteSubscriptionRequest{ProjectId: testProject, SubscriptionId: testSub})))
			return err
		}, "pubsub.subscriptions.delete", "subscription", testSub, `{"name":"billing","topic_id":"` + testTopic + `"}`},
		{"IssueCredentials", func(s *pubsub.Server) error {
			_, err := s.IssueCredentials(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.IssueCredentialsRequest{
				ProjectId: testProject, Role: pubsubv1.CredentialRole_CREDENTIAL_ROLE_PUBLISHER, UserPublicKey: testUserKey,
				Target: &pubsubv1.IssueCredentialsRequest_TopicId{TopicId: testTopic},
			})))
			return err
		}, "pubsub.credentials.issue", "credential", testUserKey, `{"role":"PUBLISHER","topic_id":"` + testTopic + `"}`},
		{"PublishMessage", func(s *pubsub.Server) error {
			_, err := s.PublishMessage(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.PublishMessageRequest{ProjectId: testProject, TopicId: testTopic, Data: []byte("secret payload")})))
			return err
		}, "pubsub.messages.publish", "topic", testTopic, `{"sequence":"9"}`},
		{"RevokeCredentials", func(s *pubsub.Server) error {
			_, err := s.RevokeCredentials(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.RevokeCredentialsRequest{ProjectId: testProject, UserPublicKey: testUserKey})))
			return err
		}, "pubsub.credentials.revoke", "credential", testUserKey, ``},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newAuditedServer(&fakeOps{topic: sampleTopic(), sub: sampleSub()}, rec)

			// Act
			err := tc.call(s)

			// Assert
			require.NoError(t, err)
			require.Len(t, rec.Events, 1)
			e := rec.Events[0]
			require.Equal(t, testProject, e.ProjectID)
			require.Equal(t, auditlog.ActorUser, e.ActorType)
			require.Equal(t, "user-1", e.ActorID)
			require.Equal(t, tc.action, e.Action)
			require.Equal(t, tc.resource, e.ResourceType)
			require.Equal(t, tc.id, e.ResourceID)
			require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
			if tc.metadata == "" {
				require.Empty(t, e.Metadata)
			} else {
				require.JSONEq(t, tc.metadata, e.Metadata)
			}
		})
	}
}

func TestServer_WriteRPCs_RecordNothingWhenTheOperationFails(t *testing.T) {
	// Arrange
	ctx := context.Background()
	rec := &fakeAuditRecorder{}
	s := newAuditedServer(&fakeOps{err: errors.New("boom")}, rec)

	// Act
	_, e1 := s.CreateTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.CreateTopicRequest{ProjectId: testProject})))
	_, e2 := s.DeleteTopic(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.DeleteTopicRequest{ProjectId: testProject})))
	_, e3 := s.IssueCredentials(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.IssueCredentialsRequest{ProjectId: testProject})))
	e4 := func() error {
		_, err := s.RevokeCredentials(connecttest.WithRequest(t, ctx, withCaller(&pubsubv1.RevokeCredentialsRequest{ProjectId: testProject})))
		return err
	}()

	// Assert
	for _, err := range []error{e1, e2, e3, e4} {
		require.Error(t, err)
	}
	require.Empty(t, rec.Events)
}

func TestServer_ReadRPCs_RecordNothing(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedServer(&fakeOps{topic: sampleTopic()}, rec)

	// Act
	_, err := s.GetTopic(connecttest.WithRequest(t, context.Background(), withCaller(&pubsubv1.GetTopicRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Empty(t, rec.Events)
}

func TestPlatformServer_SuspendAndResume_RecordAgainstTheTargetProject(t *testing.T) {
	// Arrange
	ctx := context.Background()
	rec := &fakeAuditRecorder{}
	s := pubsub.NewPlatformServer(&fakePlatformOps{}, pubsub.WithPlatformAudit(rec))

	// Act
	_, errSuspend := s.SuspendAccount(connecttest.WithRequest(t, ctx, platformReq(&pubsubv1.SuspendAccountRequest{ProjectId: testProject, Reason: "abuse #7"}, true)))
	_, errResume := s.ResumeAccount(connecttest.WithRequest(t, ctx, platformReq(&pubsubv1.ResumeAccountRequest{ProjectId: testProject}, true)))

	// Assert
	require.NoError(t, errSuspend)
	require.NoError(t, errResume)
	require.Len(t, rec.Events, 2)
	require.Equal(t, "pubsub.accounts.suspend", rec.Events[0].Action)
	require.JSONEq(t, `{"reason":"abuse #7"}`, rec.Events[0].Metadata)
	require.Equal(t, "pubsub.accounts.resume", rec.Events[1].Action)
	for _, e := range rec.Events {
		require.Equal(t, testProject, e.ProjectID)
		require.Equal(t, "account", e.ResourceType)
		require.Equal(t, testProject, e.ResourceID)
		require.Equal(t, auditlog.ActorServiceAccount, e.ActorType)
		require.Equal(t, "sa-1", e.ActorID)
	}
}

func TestPlatformServer_Suspend_RecordsNothingWhenRejected(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := pubsub.NewPlatformServer(&fakePlatformOps{err: pubsub.ErrNotFound}, pubsub.WithPlatformAudit(rec))

	// Act
	_, err := s.SuspendAccount(connecttest.WithRequest(t, context.Background(), platformReq(&pubsubv1.SuspendAccountRequest{ProjectId: testProject, Reason: "x"}, true)))
	_, errUntrusted := s.ResumeAccount(connecttest.WithRequest(t, context.Background(), platformReq(&pubsubv1.ResumeAccountRequest{ProjectId: testProject}, false)))

	// Assert
	require.Error(t, err)
	require.Error(t, errUntrusted)
	require.Empty(t, rec.Events)
}
