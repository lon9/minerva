package routing_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/authztest"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/services/routing"
)

const testInternalProject = "00000000-0000-0000-0000-000000000000"

type fakeAuditRecorder = auditlogtest.Recorder

func newAuditedServer(ops *fakeDomainOps, rec auditlog.Recorder) *routing.Server {
	return routing.NewServer(ops, authztest.NewAllowAllPermissionChecker(), routing.WithAuditRecorder(rec))
}

func TestServer_CreateCustomDomain_RecordsSuccessEventScopedToTheProject(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedServer(&fakeDomainOps{view: sampleView()}, rec)

	// Act
	_, err := s.CreateCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.CreateCustomDomainRequest{
		ProjectId: testProject, EnvironmentId: testEnv, Target: &routingv1.CreateCustomDomainRequest_ApplicationId{ApplicationId: testApp}, Hostname: "www.example.com",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []auditlog.Event{{
		ProjectID: testProject, ActorType: auditlog.ActorUser, ActorID: "user-1",
		Action: "routing.customdomains.create", ResourceType: "custom_domain", ResourceID: testDomain,
		Outcome: auditlog.OutcomeSuccess, Metadata: `{"hostname":"www.example.com"}`,
	}}, rec.Events)
}

func TestServer_DeleteCustomDomain_RecordsSuccessEvent(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedServer(&fakeDomainOps{view: sampleView()}, rec)

	// Act
	_, err := s.DeleteCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.DeleteCustomDomainRequest{
		ProjectId: testProject, CustomDomainId: testDomain,
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.Events, 1)
	require.Equal(t, "routing.customdomains.delete", rec.Events[0].Action)
	require.Equal(t, testDomain, rec.Events[0].ResourceID)
}

func TestServer_WriteRPCs_RecordNothingWhenTheOperationFails(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedServer(&fakeDomainOps{err: errors.New("boom")}, rec)

	// Act
	_, errCreate := s.CreateCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.CreateCustomDomainRequest{ProjectId: testProject})))
	_, errDelete := s.DeleteCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.DeleteCustomDomainRequest{ProjectId: testProject})))

	// Assert
	require.Error(t, errCreate)
	require.Error(t, errDelete)
	require.Empty(t, rec.Events)
}

func TestServer_ReadRPCs_RecordNothing(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedServer(&fakeDomainOps{view: sampleView()}, rec)

	// Act
	_, err := s.GetCustomDomain(connecttest.WithRequest(t, context.Background(), withCaller(&routingv1.GetCustomDomainRequest{ProjectId: testProject, CustomDomainId: testDomain})))

	// Assert
	require.NoError(t, err)
	require.Empty(t, rec.Events)
}

func TestPlatformServer_ForceRelease_RecordsReasonAgainstTheOwningProject(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := routing.NewPlatformServer(&fakePlatformOps{view: sampleView()}, routing.WithPlatformAudit(rec, testInternalProject))

	// Act
	_, err := s.ForceReleaseCustomDomain(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.ForceReleaseCustomDomainRequest{CustomDomainId: testDomain, Reason: "abuse report #7"}, true)))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.Events, 1)
	e := rec.Events[0]
	require.Equal(t, testProject, e.ProjectID)
	require.Equal(t, auditlog.ActorServiceAccount, e.ActorType)
	require.Equal(t, "routing.customdomains.forceRelease", e.Action)
	require.Equal(t, testDomain, e.ResourceID)
	require.JSONEq(t, `{"hostname":"www.example.com","reason":"abuse report #7"}`, e.Metadata)
}

func TestPlatformServer_BlockAndUnblock_RecordUnderTheInternalProject(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := routing.NewPlatformServer(&fakePlatformOps{}, routing.WithPlatformAudit(rec, testInternalProject))

	// Act
	_, errBlock := s.BlockHostname(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.BlockHostnameRequest{Hostname: "bad.example.com", Reason: "phishing"}, true)))
	_, errUnblock := s.UnblockHostname(connecttest.WithRequest(t, context.Background(), platformReq(&routingv1.UnblockHostnameRequest{Hostname: "bad.example.com"}, true)))

	// Assert
	require.NoError(t, errBlock)
	require.NoError(t, errUnblock)
	require.Len(t, rec.Events, 2)
	require.Equal(t, "routing.blockedhostnames.block", rec.Events[0].Action)
	require.Equal(t, "routing.blockedhostnames.unblock", rec.Events[1].Action)
	for _, e := range rec.Events {
		require.Equal(t, testInternalProject, e.ProjectID)
		require.Equal(t, "bad.example.com", e.ResourceID)
	}
}
