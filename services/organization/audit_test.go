package organization_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/organization"
)

type fakeAuditRecorder = auditlogtest.Recorder

// testInternalProjectID stands in for the fixed platform-scope internal
// Project ID (services/project.InternalProjectID): Organization events have
// no tenant project of their own (ADR-0058), so they are recorded under this
// fixed scope instead, mirroring services/iam/admin's platform-scope RPCs.
const testInternalProjectID = "00000000-0000-0000-0000-000000000000"

func newAuditedOrgServer(orgs *fakeOrgService, members *fakeMemberService, rec auditlog.Recorder) *organization.Server {
	return organization.NewServer(orgs, members, testInternalProjectID, organization.WithAuditRecorder(rec))
}

func requireOneAuditEvent(t *testing.T, rec *fakeAuditRecorder) auditlog.Event {
	t.Helper()
	if len(rec.Events) != 1 {
		t.Fatalf("recorded %d audit events (%+v), want exactly 1", len(rec.Events), rec.Events)
	}
	return rec.Events[0]
}

func TestServer_CreateOrganization_RecordsSuccessEventScopedToTheInternalProject(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	orgs := &fakeOrgService{createResult: organizationrepo.Organization{ID: "org-1", Name: "acme", CreatedBy: "user-1"}}
	s := newAuditedOrgServer(orgs, &fakeMemberService{}, rec)

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.CreateOrganizationRequest{Name: "acme"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	got := requireOneAuditEvent(t, rec)
	want := auditlog.Event{
		ProjectID:    testInternalProjectID,
		ActorType:    auditlog.ActorUser,
		ActorID:      "user-1",
		Action:       "organization.organizations.create",
		ResourceType: "organization",
		ResourceID:   "org-1",
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     `{"name":"acme"}`,
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_CreateOrganization_RecordsNothingWhenCreateFails(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedOrgServer(&fakeOrgService{err: organizationrepo.ErrNotFound}, &fakeMemberService{}, rec)

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.CreateOrganizationRequest{Name: "acme"})))

	// Assert
	if err == nil {
		t.Fatal("CreateOrganization succeeded, want the service error")
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want no events", rec.Events)
	}
}

func TestServer_AddMember_RecordsSuccessEventWithThePrincipalAndRole(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	members := &fakeMemberService{addResult: organizationrepo.Member{OrganizationID: "org-1", PrincipalID: "new-member", Role: "member"}}
	s := newAuditedOrgServer(&fakeOrgService{}, members, rec)

	// Act
	_, err := s.AddMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.AddMemberRequest{
		OrganizationId: "org-1", PrincipalId: "new-member", Role: "member",
	})))

	// Assert
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	got := requireOneAuditEvent(t, rec)
	want := auditlog.Event{
		ProjectID:    testInternalProjectID,
		ActorType:    auditlog.ActorUser,
		ActorID:      "user-1",
		Action:       "organization.members.create",
		ResourceType: "organization_member",
		ResourceID:   "org-1",
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     `{"principal_id":"new-member","role":"member"}`,
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_AddMember_RecordsNothingWhenCallerIsNotOwner(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	members := &fakeMemberService{err: organization.ErrNotOwner}
	s := newAuditedOrgServer(&fakeOrgService{}, members, rec)

	// Act
	_, err := s.AddMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.AddMemberRequest{OrganizationId: "org-1", PrincipalId: "new-member", Role: "member"})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want no events", rec.Events)
	}
}

func TestServer_RemoveMember_RecordsSuccessEventWithThePrincipal(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedOrgServer(&fakeOrgService{}, &fakeMemberService{}, rec)

	// Act
	_, err := s.RemoveMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.RemoveMemberRequest{OrganizationId: "org-1", PrincipalId: "member-1"})))

	// Assert
	if err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	got := requireOneAuditEvent(t, rec)
	want := auditlog.Event{
		ProjectID:    testInternalProjectID,
		ActorType:    auditlog.ActorUser,
		ActorID:      "user-1",
		Action:       "organization.members.delete",
		ResourceType: "organization_member",
		ResourceID:   "org-1",
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     `{"principal_id":"member-1"}`,
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_RemoveMember_RecordsNothingWhenRemovingTheLastOwnerIsRejected(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	members := &fakeMemberService{err: organizationrepo.ErrLastOwner}
	s := newAuditedOrgServer(&fakeOrgService{}, members, rec)

	// Act
	_, err := s.RemoveMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.RemoveMemberRequest{OrganizationId: "org-1", PrincipalId: "owner-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v, want CodeFailedPrecondition", connect.CodeOf(err))
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want no events", rec.Events)
	}
}

func TestServer_ReadOperations_AreNotAudited(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	orgs := &fakeOrgService{getResult: organizationrepo.Organization{ID: "org-1"}}
	s := newAuditedOrgServer(orgs, &fakeMemberService{}, rec)

	// Act
	_, getErr := s.GetOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.GetOrganizationRequest{OrganizationId: "org-1"})))
	_, listErr := s.ListOrganizations(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.ListOrganizationsRequest{})))
	_, membersErr := s.ListMembers(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.ListMembersRequest{OrganizationId: "org-1"})))

	// Assert
	if getErr != nil || listErr != nil || membersErr != nil {
		t.Fatalf("GetOrganization err = %v, ListOrganizations err = %v, ListMembers err = %v", getErr, listErr, membersErr)
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want no events for reads", rec.Events)
	}
}

func TestServer_CreateOrganization_RecordsNothingForAnUnauthenticatedCaller(t *testing.T) {
	// Arrange: no ForwardAuth headers, so there is no actor to attribute -
	// callerPrincipalID already fails the RPC before recordEvent could run.
	rec := &fakeAuditRecorder{}
	s := newAuditedOrgServer(&fakeOrgService{}, &fakeMemberService{}, rec)

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), &organizationv1.CreateOrganizationRequest{Name: "acme"}))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want CodeUnauthenticated", err)
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want no events", rec.Events)
	}
}

func TestServer_CreateOrganization_RecordsTheClientTheCallersTokenWasIssuedTo(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	orgs := &fakeOrgService{createResult: organizationrepo.Organization{ID: "org-1", Name: "acme"}}
	s := newAuditedOrgServer(orgs, &fakeMemberService{}, rec)
	req := withCallerHeaders(&organizationv1.CreateOrganizationRequest{Name: "acme"})
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalClientID, "mcp-client")

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	if got := requireOneAuditEvent(t, rec).Metadata; got != `{"client_id":"mcp-client","name":"acme"}` {
		t.Errorf("metadata = %s, want the name and the client_id", got)
	}
}

func TestNewServer_WithoutAuditRecorderStillServes(t *testing.T) {
	// Arrange: no option, as in every existing caller and test.
	orgs := &fakeOrgService{createResult: organizationrepo.Organization{ID: "org-1", Name: "acme"}}
	s := organization.NewServer(orgs, &fakeMemberService{}, testInternalProjectID)

	// Act
	_, err := s.CreateOrganization(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.CreateOrganizationRequest{Name: "acme"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateOrganization without a recorder: %v", err)
	}
}

func TestServer_RemoveMember_StillRecordsTheExclusionWhenRemovingProjectAccessFailed(t *testing.T) {
	// Arrange: the member is already excluded; only the access removal failed.
	rec := &fakeAuditRecorder{}
	members := &fakeMemberService{err: organization.ErrAccessRemovalFailed}
	s := newAuditedOrgServer(&fakeOrgService{}, members, rec)

	// Act
	_, err := s.RemoveMember(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&organizationv1.RemoveMemberRequest{OrganizationId: "org-1", PrincipalId: "member-1"})))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("code = %v, want CodeUnavailable", connect.CodeOf(err))
	}
	if got := requireOneAuditEvent(t, rec); got.Action != "organization.members.delete" || got.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("event = %+v, want a successful organization.members.delete", got)
	}
}
